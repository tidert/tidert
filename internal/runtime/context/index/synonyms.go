package index

import "strings"

type SynonymTable struct {
	canonical map[string]int

	buckets [][]string
}

func NewSynonymTable(groups [][]string) *SynonymTable {
	t := &SynonymTable{canonical: make(map[string]int)}
	for _, g := range groups {
		bucket := make([]string, 0, len(g))
		bucketID := len(t.buckets)
		for _, raw := range g {
			w := strings.ToLower(strings.TrimSpace(raw))
			if w == "" {
				continue
			}
			if _, exists := t.canonical[w]; exists {
				continue
			}
			t.canonical[w] = bucketID
			bucket = append(bucket, w)
		}
		if len(bucket) > 0 {
			t.buckets = append(t.buckets, bucket)
		}
	}
	return t
}

func (t *SynonymTable) Expand(token string) []string {
	if t == nil {
		return []string{token}
	}
	lower := strings.ToLower(token)
	id, ok := t.canonical[lower]
	if !ok {
		return []string{lower}
	}
	bucket := t.buckets[id]
	out := make([]string, len(bucket))
	copy(out, bucket)
	return out
}

func (t *SynonymTable) Includes(a, b string) bool {
	la := strings.ToLower(a)
	lb := strings.ToLower(b)
	if la == lb {
		return true
	}
	if t == nil {
		return false
	}
	ida, oka := t.canonical[la]
	idb, okb := t.canonical[lb]
	return oka && okb && ida == idb
}

func (t *SynonymTable) Size() int {
	if t == nil {
		return 0
	}
	return len(t.buckets)
}

func DefaultSynonyms() *SynonymTable {
	return NewSynonymTable([][]string{
		{"read", "lire", "fetch", "load", "get", "show", "afficher"},
		{"write", "ecrire", "écrire", "save", "store", "enregistrer"},
		{"edit", "modify", "modifier", "update", "change", "changer"},
		{"delete", "remove", "destroy", "erase", "supprimer", "effacer"},
		{"search", "find", "chercher", "trouver", "lookup", "query"},
		{"list", "lister", "browse", "show", "enumerate"},
		{"copy", "copier", "duplicate", "dupliquer", "clone"},
		{"move", "deplacer", "déplacer", "rename", "renommer"},
		{"http", "https", "web", "url", "request"},
		{"post", "send", "envoyer", "submit"},
		{"download", "telecharger", "télécharger", "fetch"},
		{"upload", "televerser", "téléverser", "send"},
		{"bash", "shell", "command", "commande", "exec", "execute", "run"},
		{"kill", "terminate", "stop", "arreter", "arrêter"},
		{"query", "sql", "request", "requete", "requête"},
		{"insert", "add", "ajouter"},
		{"remember", "memoriser", "mémoriser", "save", "store"},
		{"forget", "oublier", "clear", "delete"},
		{"recall", "rappeler", "remember", "fetch"},
		{"create", "new", "make", "creer", "créer"},
		{"open", "ouvrir", "launch"},
		{"close", "fermer", "stop"},
		{"start", "demarrer", "démarrer", "launch", "lancer"},
	})
}
