package parse

import (
	"reflect"
	"sort"
	"strings"
	"sync"
)

const (
	homeMaxDepth   = 5
	homeMaxPerName = 6
	homeMaxShown   = 3
)

type homeIndex struct {
	once  sync.Once
	homes map[string][]string
}

var homes homeIndex

var (
	schemaRootMu sync.RWMutex
	schemaRootT  reflect.Type
)

func setSchemaRoot(t reflect.Type) {
	schemaRootMu.Lock()
	if schemaRootT == nil {
		schemaRootT = t
	}
	schemaRootMu.Unlock()
}

func schemaRoot() reflect.Type {
	schemaRootMu.RLock()
	defer schemaRootMu.RUnlock()
	return schemaRootT
}

// FieldHomes lists where a yaml key actually lives in the schema, read from the
// schema itself so it cannot drift. A key with many homes (config, id, name)
// carries no information and is left out.
func FieldHomes(root reflect.Type, name string) []string {
	if root == nil {
		return nil
	}
	homes.once.Do(func() {
		homes.homes = map[string][]string{}
		collectHomes(root, "", 0, map[reflect.Type]bool{}, homes.homes)
		for k, v := range homes.homes {
			if len(v) > homeMaxPerName {
				delete(homes.homes, k)
				continue
			}
			sort.Slice(v, func(i, j int) bool {
				di, dj := strings.Count(v[i], "."), strings.Count(v[j], ".")
				if di != dj {
					return di < dj
				}
				return v[i] < v[j]
			})
			if len(v) > homeMaxShown {
				homes.homes[k] = v[:homeMaxShown]
			}
		}
	})
	return homes.homes[name]
}

func collectHomes(t reflect.Type, prefix string, depth int, seen map[reflect.Type]bool, out map[string][]string) {
	if depth > homeMaxDepth {
		return
	}
	t = deref(t)
	if t.Kind() != reflect.Struct || seen[t] {
		return
	}
	seen[t] = true
	defer delete(seen, t)

	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("yaml")
		if tag == "-" {
			continue
		}
		name := splitTagName(tag)
		if name == "" {
			name = lowerFirst(f.Name)
		}

		ft := deref(f.Type)
		if hasFlag(tag, "inline") && ft.Kind() == reflect.Struct {
			collectHomes(ft, prefix, depth, seen, out)
			continue
		}

		child := name
		if prefix != "" {
			child = prefix + "." + name
		}
		if prefix != "" {
			out[name] = appendUnique(out[name], child)
		}

		switch ft.Kind() {
		case reflect.Struct:
			collectHomes(ft, child, depth+1, seen, out)
		case reflect.Slice, reflect.Array:
			collectHomes(ft.Elem(), child+"[]", depth+1, seen, out)
		case reflect.Map:
			collectHomes(ft.Elem(), child+".*", depth+1, seen, out)
		}
	}
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func deref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return t
}

func formatHomes(list []string) string {
	switch len(list) {
	case 0:
		return ""
	case 1:
		return list[0]
	case 2:
		return list[0] + " or " + list[1]
	default:
		return strings.Join(list[:len(list)-1], ", ") + " or " + list[len(list)-1]
	}
}
