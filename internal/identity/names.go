package identity

type persona struct {
	Name    string
	Profile string
}

var defaultNames = []persona{
	{"Emma", "f"},
	{"Marc", "m"},
	{"Lea", "f"},
	{"Hugo", "m"},
	{"Nina", "f"},
	{"Omar", "m"},
	{"Sara", "f"},
	{"Tom", "m"},
	{"Mila", "f"},
	{"Leo", "m"},
	{"Lina", "f"},
	{"Max", "m"},
	{"Maya", "f"},
	{"Noah", "m"},
	{"Iris", "f"},
	{"Adam", "m"},
	{"Jade", "f"},
	{"Sam", "m"},
	{"Anna", "f"},
	{"Ben", "m"},
	{"Hana", "f"},
	{"Luc", "m"},
	{"Nora", "f"},
	{"Theo", "m"},
	{"Eva", "f"},
	{"Oscar", "m"},
	{"Zoe", "f"},
	{"Ivan", "m"},
	{"Rosa", "f"},
	{"Kai", "m"},
	{"Elsa", "f"},
	{"Tim", "m"},
	{"Mia", "f"},
	{"Dan", "m"},
	{"Lou", "f"},
	{"Eli", "m"},
	{"Ines", "f"},
	{"Ravi", "m"},
	{"Alba", "f"},
	{"Enzo", "m"},
}

var legacyPersonaNames = map[string]bool{
	"Léa Martin":      true,
	"Marc Diallo":     true,
	"Sofia Rossi":     true,
	"Karim Benali":    true,
	"Yuki Tanaka":     true,
	"Amara Okafor":    true,
	"Lucas Moreau":    true,
	"Inès Haddad":     true,
	"Noah Schneider":  true,
	"Chloé Dubois":    true,
	"Ravi Sharma":     true,
	"Elena Petrova":   true,
	"Omar Fall":       true,
	"Camille Laurent": true,
	"Mei Chen":        true,
	"Hugo Bernard":    true,
	"Aïcha Traoré":    true,
	"Mateo García":    true,
	"Nina Kowalski":   true,
	"Samuel Mensah":   true,
	"Zoé Lefèvre":     true,
	"Arjun Patel":     true,
	"Clara Weber":     true,
	"Youssef Amrani":  true,
	"Hana Kim":        true,
	"Théo Girard":     true,
	"Fatou Ndiaye":    true,
	"Leo Rossi":       true,
	"Maya Cohen":      true,
	"Diego Santos":    true,
	"Sara Lindqvist":  true,
	"Adam Nowak":      true,
	"Lina Mansour":    true,
	"Ethan Brooks":    true,
	"Aya Nakamura":    true,
	"Jonas Berg":      true,
	"Priya Nair":      true,
	"Gabriel Costa":   true,
	"Kenji Mori":      true,
	"Tariq Aziz":      true,
}

func profileOf(name string) string {
	for _, p := range defaultNames {
		if p.Name == name {
			return p.Profile
		}
	}
	return ""
}

func personaAvatar(name, handle string) string {
	if p := profileOf(name); p != "" {
		return "dicebear:avataaars-" + p + ":" + handle
	}
	return ""
}

func nameSeed(appID string) int {
	h := 0
	for _, r := range appID {
		h = (h*31 + int(r)) & 0x7fffffff
	}
	return h
}
