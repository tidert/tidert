package bifrost

import (
	"encoding/json"
	"hash/maphash"
	"math"
	"sync"

	providerUtils "github.com/maximhq/bifrost/core/providers/utils"
	schemas "github.com/maximhq/bifrost/core/schemas"
)

var openAIFormatProviders = map[schemas.ModelProvider]bool{
	schemas.OpenAI: true,
	schemas.VLLM:   true,
	schemas.Ollama: true,
	schemas.SGL:    true,
}

func encodedSchemasFit(provider schemas.ModelProvider, model string) bool {
	if !openAIFormatProviders[provider] {
		return false
	}
	caps := schemas.ResolveModelCaps(provider, model)
	if schemas.IsMoonshotModel(caps.Model()) {
		return false
	}
	relaxed := schemas.IsDeepSeekModel(caps.Model())
	return providerUtils.ToolSchemaPolicy{
		NormalizeNULEscape: !caps.SupportsRegexNULEscape(!relaxed),
		StripLookaround:    !caps.SupportsRegexLookaround(!relaxed),
		DropPattern:        !caps.SupportsSchemaPattern(true),
		StringFormats:      caps.SupportedSchemaFormats(nil),
	}.IsZero()
}

type schemaPrint [2]uint64

const maxEncodedSchemas = 4096

var (
	schemaSeeds      = [2]maphash.Seed{maphash.MakeSeed(), maphash.MakeSeed()}
	encodedSchemasMu sync.RWMutex
	encodedSchemas   = map[schemaPrint]*schemas.ToolFunctionParameters{}
)

func encodedParameters(raw map[string]any) *schemas.ToolFunctionParameters {
	key, ok := printSchema(raw)
	if !ok {
		return convertJSONSchema(raw)
	}
	encodedSchemasMu.RLock()
	params, known := encodedSchemas[key]
	encodedSchemasMu.RUnlock()
	if known {
		return params
	}
	params, ok = encodeParameters(raw)
	if !ok {
		return convertJSONSchema(raw)
	}
	encodedSchemasMu.Lock()
	if len(encodedSchemas) >= maxEncodedSchemas {
		clear(encodedSchemas)
	}
	encodedSchemas[key] = params
	encodedSchemasMu.Unlock()
	return params
}

func encodeParameters(raw map[string]any) (*schemas.ToolFunctionParameters, bool) {
	params := convertJSONSchema(raw).Normalized()
	encoded := schemas.NewOrderedMapWithCapacity(params.Properties.Len())
	failed := false
	params.Properties.Range(func(name string, value any) bool {
		b, err := schemas.MarshalSorted(value)
		if err != nil {
			failed = true
			return false
		}
		encoded.Set(name, json.RawMessage(b))
		return true
	})
	if failed {
		return nil, false
	}
	params.Properties = encoded
	return params, true
}

func printSchema(raw map[string]any) (schemaPrint, bool) {
	var p schemaPrint
	for i := range p {
		h, ok := printValue(schemaSeeds[i], raw)
		if !ok {
			return schemaPrint{}, false
		}
		p[i] = h
	}
	return p, true
}

func mix(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	return x ^ x>>31
}

func printValue(seed maphash.Seed, v any) (uint64, bool) {
	switch val := v.(type) {
	case nil:
		return mix(1), true
	case bool:
		if val {
			return mix(2), true
		}
		return mix(3), true
	case string:
		return mix(maphash.String(seed, val) ^ 4), true
	case float64:
		return mix(math.Float64bits(val) ^ 5), true
	case int:
		return mix(uint64(val) ^ 6), true
	case int64:
		return mix(uint64(val) ^ 6), true
	case []string:
		acc := mix(uint64(len(val)) ^ 7)
		for _, s := range val {
			acc = mix(acc*31 + maphash.String(seed, s))
		}
		return acc, true
	case []any:
		acc := mix(uint64(len(val)) ^ 8)
		for _, item := range val {
			h, ok := printValue(seed, item)
			if !ok {
				return 0, false
			}
			acc = mix(acc*31 + h)
		}
		return acc, true
	case map[string]any:
		var sum uint64
		for k, item := range val {
			h, ok := printValue(seed, item)
			if !ok {
				return 0, false
			}
			sum += mix(maphash.String(seed, k) ^ mix(h+9))
		}
		return mix(sum ^ uint64(len(val)) ^ 10), true
	}
	return 0, false
}
