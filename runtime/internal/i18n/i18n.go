package i18n

import (
	"embed"
	"path"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

//go:embed catalogs
var catalogFS embed.FS

const SourceLanguage = "fr"

const fallbackLanguage = "en"

var (
	catalogsOnce sync.Once
	catalogs     map[string]map[string]string
)

func loadCatalogs() {
	catalogs = map[string]map[string]string{}
	entries, err := catalogFS.ReadDir("catalogs")
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".yaml") {
			continue
		}
		raw, err := catalogFS.ReadFile(path.Join("catalogs", name))
		if err != nil {
			continue
		}
		m := map[string]string{}
		if yaml.Unmarshal(raw, &m) != nil {
			continue
		}
		catalogs[strings.TrimSuffix(name, ".yaml")] = m
	}
}

func Catalog(lang string) map[string]string {
	catalogsOnce.Do(loadCatalogs)
	lang = NormalizeLanguage(lang)
	if lang == SourceLanguage {
		return nil
	}
	return catalogs[lang]
}

func NormalizeLanguage(lang string) string {
	lang = strings.TrimSpace(lang)
	if lang == "" || lang == SourceLanguage {
		return SourceLanguage
	}
	catalogsOnce.Do(loadCatalogs)
	if _, ok := catalogs[lang]; ok {
		return lang
	}
	if base, _, found := strings.Cut(lang, "-"); found {
		if base == SourceLanguage {
			return SourceLanguage
		}
		if _, ok := catalogs[base]; ok {
			return base
		}
	}
	if _, ok := catalogs[fallbackLanguage]; ok {
		return fallbackLanguage
	}
	return SourceLanguage
}

func Languages() []string {
	catalogsOnce.Do(loadCatalogs)
	out := []string{SourceLanguage}
	for k := range catalogs {
		out = append(out, k)
	}
	return out
}

func CatalogPairs(lang string) map[string]string {
	out := map[string]string{}
	for k, v := range Catalog(lang) {
		if v != "" && v != k {
			out[k] = v
		}
	}
	return out
}

func Translate(lang, s string) string {
	if t, ok := Catalog(lang)[s]; ok && t != "" {
		return t
	}
	return s
}
