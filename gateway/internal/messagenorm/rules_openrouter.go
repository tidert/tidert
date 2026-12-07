package messagenorm

// OpenRouter quirks:
//   - `HTTP-Referer` and `X-Title` credit the calling app on OpenRouter's
//     rankings. Optional: sent only when the developer names their app
//     (FLUXRT_GATEWAY_APP_URL / FLUXRT_GATEWAY_APP_NAME).
//   - Accepts a `provider` object in the body for routing preferences
//     (preserve as-is, no normalisation needed).
//   - The model name often carries a vendor prefix (e.g.
//     "anthropic/claude-3.5-sonnet"). Universal rules handle this
//     transparently.

func init() {
	registry.setProviderRules(ProviderOpenRouter, []Rule{
		ruleOpenRouterEnsureRefererHeader,
	})
}

var appURL, appName string

func SetAppIdentity(url, name string) {
	if url != "" {
		appURL = url
	}
	if name != "" {
		appName = name
	}
}

var ruleOpenRouterEnsureRefererHeader = Rule{
	Name: "openrouter_ensure_referer_header",
	Applies: func(req *Request) bool {
		if appURL == "" && appName == "" {
			return false
		}
		if req.Headers == nil {
			return true
		}
		_, hasReferer := req.Headers["HTTP-Referer"]
		_, hasTitle := req.Headers["X-Title"]
		return !hasReferer || !hasTitle
	},
	Apply: func(req *Request) {
		if req.Headers == nil {
			req.Headers = make(map[string]string, 2)
		}
		if _, ok := req.Headers["HTTP-Referer"]; !ok && appURL != "" {
			req.Headers["HTTP-Referer"] = appURL
		}
		if _, ok := req.Headers["X-Title"]; !ok && appName != "" {
			req.Headers["X-Title"] = appName
		}
	},
}
