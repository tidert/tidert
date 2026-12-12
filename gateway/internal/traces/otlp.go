package traces

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	coltrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

type Limits struct {
	MaxAttributes int
	MaxValueBytes int
}

var ErrFormat = errors.New("traces: the body is not an OTLP trace export")

func Decode(body []byte, contentType string, lim Limits) ([]Span, error) {
	var req coltrace.ExportTraceServiceRequest
	var err error
	if strings.Contains(contentType, "json") {
		err = protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(body, &req)
	} else {
		err = proto.Unmarshal(body, &req)
	}
	if err != nil {
		return nil, ErrFormat
	}
	var out []Span
	for _, rs := range req.ResourceSpans {
		service := ""
		if rs.Resource != nil {
			for _, kv := range rs.Resource.Attributes {
				if kv.Key == "service.name" {
					service = kv.Value.GetStringValue()
				}
			}
		}
		for _, ss := range rs.ScopeSpans {
			for _, sp := range ss.Spans {
				if s, ok := fromProto(sp, service, lim); ok {
					out = append(out, s)
				}
			}
		}
	}
	return out, nil
}

func fromProto(sp *tracepb.Span, service string, lim Limits) (Span, bool) {
	if len(sp.TraceId) != 16 || len(sp.SpanId) != 8 || allZero(sp.TraceId) || allZero(sp.SpanId) {
		return Span{}, false
	}
	s := Span{
		TraceID:    hex.EncodeToString(sp.TraceId),
		SpanID:     hex.EncodeToString(sp.SpanId),
		Service:    clip(service, lim.MaxValueBytes),
		Name:       clip(sp.Name, lim.MaxValueBytes),
		StartNs:    int64(sp.StartTimeUnixNano),
		EndNs:      int64(sp.EndTimeUnixNano),
		Attributes: map[string]any{},
	}
	if len(sp.ParentSpanId) == 8 && !allZero(sp.ParentSpanId) {
		s.ParentSpanID = hex.EncodeToString(sp.ParentSpanId)
	}
	if s.EndNs < s.StartNs {
		s.EndNs = s.StartNs
	}
	if sp.Status != nil {
		s.StatusCode = int(sp.Status.Code)
		s.StatusMessage = clip(sp.Status.Message, lim.MaxValueBytes)
	}
	for _, kv := range sp.Attributes {
		if lim.MaxAttributes > 0 && len(s.Attributes) >= lim.MaxAttributes {
			break
		}
		s.Attributes[clip(kv.Key, 256)] = value(kv.Value, lim.MaxValueBytes)
	}
	for _, ev := range sp.Events {
		if ev.Name == "exception" {
			s.IsError = true
		}
	}
	s.derive()
	return s, true
}

func value(v *commonpb.AnyValue, max int) any {
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return clip(x.StringValue, max)
	case *commonpb.AnyValue_BoolValue:
		return x.BoolValue
	case *commonpb.AnyValue_IntValue:
		return float64(x.IntValue)
	case *commonpb.AnyValue_DoubleValue:
		return x.DoubleValue
	case *commonpb.AnyValue_ArrayValue, *commonpb.AnyValue_KvlistValue:
		b, _ := protojson.Marshal(v)
		var out any
		if json.Unmarshal(b, &out) == nil {
			if raw, err := json.Marshal(out); err == nil && (max <= 0 || len(raw) <= max) {
				return out
			}
		}
		return clip(string(b), max)
	case *commonpb.AnyValue_BytesValue:
		return clip(hex.EncodeToString(x.BytesValue), max)
	}
	return nil
}

func clip(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func allZero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}
