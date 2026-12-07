package channels

var WiredAdapters = []string{
	"webhook",
	"cron",
	"rss",
	"telegram",
	"whatsapp",
	"discord",
	"connector",
	"primitives",
}

func AdapterIsWired(name string) bool {
	for _, a := range WiredAdapters {
		if a == name {
			return true
		}
	}
	return false
}

type AdapterParam struct {
	Name     string
	Type     string
	Required bool
	Secret   bool
}

var AdapterParams = map[string][]AdapterParam{
	"webhook": {
		{Name: "inbound_path", Type: "string", Required: true},
		{Name: "auth", Type: "string"},
		{Name: "api_key", Type: "string", Secret: true},
		{Name: "api_key_header", Type: "string"},
		{Name: "signature_secret", Type: "string", Secret: true},
		{Name: "signature_header", Type: "string"},
		{Name: "signature_scheme", Type: "string"},
		{Name: "max_payload_bytes", Type: "integer"},
		{Name: "callback_url", Type: "string"},
		{Name: "allow_private_callbacks", Type: "boolean"},
	},
	"cron": {
		{Name: "schedule", Type: "string", Required: true},
		{Name: "timezone", Type: "string"},
	},
	"rss": {
		{Name: "url", Type: "string", Required: true},
		{Name: "interval", Type: "integer"},
	},
	"telegram": {
		{Name: "token", Type: "string", Required: true, Secret: true},
		{Name: "interval", Type: "integer"},
		{Name: "api_base", Type: "string"},
	},
	"discord": {
		{Name: "token", Type: "string", Required: true, Secret: true},
		{Name: "intents", Type: "integer"},
		{Name: "api_base", Type: "string"},
	},
	"whatsapp": {
		{Name: "inbound_path", Type: "string", Required: true},
		{Name: "verify_token", Type: "string", Secret: true},
		{Name: "app_secret", Type: "string", Secret: true},
		{Name: "access_token", Type: "string", Secret: true},
		{Name: "phone_number_id", Type: "string"},
		{Name: "api_base", Type: "string"},
		{Name: "api_version", Type: "string"},
	},
	"connector": {
		{Name: "connector", Type: "string", Required: true},
		{Name: "trigger", Type: "string", Required: true},
		{Name: "interval", Type: "integer"},
	},
	"primitives": {},
}
