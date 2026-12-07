package credentials

import "strings"

type Provider struct {
	ID          string  `json:"id"`
	DisplayName string  `json:"display_name"`
	Category    string  `json:"category"`
	Type        string  `json:"type"`
	Icon        string  `json:"icon"`
	Description string  `json:"description,omitempty"`
	DocsURL     string  `json:"docs_url,omitempty"`
	Fields      []Field `json:"fields"`
	Verify      *Verify `json:"verify,omitempty"`
}

type Verify struct {
	Endpoint     string `json:"endpoint"`
	Method       string `json:"method,omitempty"`
	AuthTemplate string `json:"auth_template,omitempty"`
	SuccessCodes []int  `json:"success_codes,omitempty"`
}

// Default local-server addresses so picking the provider and pressing save
// is enough on a normal install. Must match the builder's LOCAL_BASE_URL map
// (builder/src/foundation/brain-mode.ts) - that's what the Brain form writes
// into the app's YAML when Local mode is picked; this is what lets the
// daemon actually discover the running server's model list to populate the
// picker in the first place. Without a matching catalog entry here, the
// frontend's Local-provider dropdown offers a choice that can never resolve
// to a credential, so it silently lists no models no matter what's running.
const (
	ollamaDefaultBaseURL   = "http://localhost:11434"
	lmStudioDefaultBaseURL = "http://localhost:1234"
	vllmDefaultBaseURL     = "http://localhost:8000"
)

// HasFieldDefaults reports a provider that can be created from an empty form
// because the catalogue already knows what to put in it.
func HasFieldDefaults(providerName string) bool {
	for _, p := range Catalog() {
		if !strings.EqualFold(p.ID, providerName) {
			continue
		}
		for _, f := range p.Fields {
			if f.Default != "" {
				return true
			}
		}
		return false
	}
	return false
}

// applyFieldDefaults fills in what the catalogue declares a default for, so a
// provider that needs nothing typed - a local Ollama - still stores a usable
// address when the caller sends an empty form.
func applyFieldDefaults(providerName string, fields map[string]string) map[string]string {
	for _, p := range Catalog() {
		if !strings.EqualFold(p.ID, providerName) {
			continue
		}
		for _, f := range p.Fields {
			if f.Default == "" {
				continue
			}
			if fields == nil {
				fields = map[string]string{}
			}
			if strings.TrimSpace(fields[f.Name]) == "" {
				fields[f.Name] = f.Default
			}
		}
		break
	}
	return fields
}

type Field struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Type        string `json:"type"`
	Required    bool   `json:"required"`
	Masked      bool   `json:"masked,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	PrefixCheck string `json:"prefix_check,omitempty"`
	Help        string `json:"help,omitempty"`
	// Default pre-fills the form so a local provider is one click away.
	Default string `json:"default,omitempty"`
}

func apiKeyField(placeholder, prefix string) Field {
	return Field{
		Name:        "api_key",
		Label:       "API key",
		Type:        "password",
		Required:    true,
		Masked:      true,
		Placeholder: placeholder,
		PrefixCheck: prefix,
	}
}

var verifyRecipes = map[string]*Verify{
	"openai":     {Endpoint: "https://api.openai.com/v1/models", AuthTemplate: "Authorization: Bearer {api_key}"},
	"anthropic":  {Endpoint: "https://api.anthropic.com/v1/models", AuthTemplate: "x-api-key: {api_key}\nanthropic-version: 2023-06-01"},
	"google":     {Endpoint: "https://generativelanguage.googleapis.com/v1beta/models?key={api_key}"},
	"deepseek":   {Endpoint: "https://api.deepseek.com/models", AuthTemplate: "Authorization: Bearer {api_key}"},
	"mistral":    {Endpoint: "https://api.mistral.ai/v1/models", AuthTemplate: "Authorization: Bearer {api_key}"},
	"groq":       {Endpoint: "https://api.groq.com/openai/v1/models", AuthTemplate: "Authorization: Bearer {api_key}"},
	"openrouter": {Endpoint: "https://openrouter.ai/api/v1/key", AuthTemplate: "Authorization: Bearer {api_key}"},
}

func Catalog() []Provider {
	out := buildCatalog()
	for i := range out {
		if v, ok := verifyRecipes[out[i].ID]; ok {
			out[i].Verify = v
		}
	}
	return out
}

func buildCatalog() []Provider {
	return []Provider{
		{ID: "openai", DisplayName: "OpenAI", Category: "llm", Type: "api_key", Icon: "openai",
			Description: "GPT, embeddings, audio, vision.", DocsURL: "https://platform.openai.com/api-keys",
			Fields: []Field{apiKeyField("sk-proj-...", "sk-")}},
		{ID: "anthropic", DisplayName: "Anthropic", Category: "llm", Type: "api_key", Icon: "anthropic",
			Description: "Claude models.", DocsURL: "https://console.anthropic.com/settings/keys",
			Fields: []Field{apiKeyField("sk-ant-...", "sk-ant-")}},
		{ID: "google", DisplayName: "Google Gemini", Category: "llm", Type: "api_key", Icon: "google",
			Description: "Gemini models via AI Studio.", DocsURL: "https://aistudio.google.com/app/apikey",
			Fields: []Field{apiKeyField("AIza...", "")}},
		{ID: "deepseek", DisplayName: "DeepSeek", Category: "llm", Type: "api_key", Icon: "deepseek",
			Description: "DeepSeek chat & reasoning.", DocsURL: "https://platform.deepseek.com/api_keys",
			Fields: []Field{apiKeyField("sk-...", "sk-")}},
		{ID: "mistral", DisplayName: "Mistral", Category: "llm", Type: "api_key", Icon: "mistral",
			Description: "Mistral & Codestral models.", DocsURL: "https://console.mistral.ai/api-keys",
			Fields: []Field{apiKeyField("", "")}},
		{ID: "groq", DisplayName: "Groq", Category: "llm", Type: "api_key", Icon: "groq",
			Description: "Low-latency inference.", DocsURL: "https://console.groq.com/keys",
			Fields: []Field{apiKeyField("gsk_...", "gsk_")}},
		{ID: "openrouter", DisplayName: "OpenRouter", Category: "llm", Type: "api_key", Icon: "openrouter",
			Description: "Unified gateway to many models.", DocsURL: "https://openrouter.ai/keys",
			Fields: []Field{apiKeyField("sk-or-...", "sk-or-")}},
		{ID: "ollama", DisplayName: "Ollama (local)", Category: "llm", Type: "api_key", Icon: "ollama",
			Description: "Models running on your own machine. Nothing leaves it, and no key is needed.",
			DocsURL:     "https://ollama.com/download",
			Fields: []Field{{
				Name: "base_url", Label: "Server URL", Type: "text", Required: true,
				Placeholder: ollamaDefaultBaseURL, Default: ollamaDefaultBaseURL,
				Help: "The address Ollama listens on. Keep the default unless you moved it.",
			}}},
		{ID: "lm_studio", DisplayName: "LM Studio (local)", Category: "llm", Type: "api_key", Icon: "ollama",
			Description: "Models running on your own machine via LM Studio's local server. Nothing leaves it, and no key is needed.",
			DocsURL:     "https://lmstudio.ai/docs/local-server",
			Fields: []Field{{
				Name: "base_url", Label: "Server URL", Type: "text", Required: true,
				Placeholder: lmStudioDefaultBaseURL, Default: lmStudioDefaultBaseURL,
				Help: "The address LM Studio's local server listens on (Developer tab → Start Server). Keep the default unless you moved it.",
			}}},
		{ID: "vllm", DisplayName: "vLLM (local)", Category: "llm", Type: "api_key", Icon: "ollama",
			Description: "Models running on your own machine via vLLM's OpenAI-compatible server. Nothing leaves it, and no key is needed.",
			DocsURL:     "https://docs.vllm.ai/en/latest/serving/openai_compatible_server.html",
			Fields: []Field{{
				Name: "base_url", Label: "Server URL", Type: "text", Required: true,
				Placeholder: vllmDefaultBaseURL, Default: vllmDefaultBaseURL,
				Help: "The address vLLM's OpenAI-compatible server listens on. Keep the default unless you moved it.",
			}}},
		{ID: "github_copilot", DisplayName: "GitHub Copilot", Category: "llm", Type: "device_code", Icon: "github",
			Description: "Use your GitHub Copilot subscription as an LLM backend. Sign in with GitHub (device flow) — no key to paste.",
			DocsURL:     "https://github.com/settings/copilot",
			Fields:      []Field{}},
	}
}
