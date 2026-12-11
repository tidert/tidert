package lsp

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	snakeNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	enumTypeRe  = regexp.MustCompile(`(?i)^enum\s*\(.+\)$`)
)

type colInfo struct {
	nullable bool
	primary  bool
}

// validateJSONFile runs syntax validation for every JSON file, then the
// TideRT Antigravity schema contract when the basename matches.
func validateJSONFile(path, content string) []Diagnostic {
	if d := validateJSON(content); len(d) > 0 {
		return d
	}
	base := filepath.Base(filepath.ToSlash(path))
	if base == "schema.antigravity.json" || strings.HasSuffix(base, ".antigravity.json") {
		return validateAntigravitySchema(content)
	}
	return nil
}

func validateAntigravitySchema(content string) []Diagnostic {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(trimmed, "```") {
		return []Diagnostic{{
			Line: 1, Column: 1, Severity: "error", Source: "antigravity",
			Message: "remove markdown fences — schema.antigravity.json must be pure JSON",
		}}
	}

	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(content), &root); err != nil {
		// validateJSON already passed; treat as non-object.
		return []Diagnostic{{
			Line: 1, Column: 1, Severity: "error", Source: "antigravity",
			Message: "top-level value must be a JSON object { \"tables\": [...], \"relationships\": [...] }",
		}}
	}

	var diags []Diagnostic
	tablesRaw, hasTables := root["tables"]
	relsRaw, hasRels := root["relationships"]
	if !hasTables {
		diags = append(diags, Diagnostic{
			Line: 1, Column: 1, Severity: "error", Source: "antigravity",
			Message: `missing required top-level key "tables"`,
		})
	}
	if !hasRels {
		diags = append(diags, Diagnostic{
			Line: 1, Column: 1, Severity: "error", Source: "antigravity",
			Message: `missing required top-level key "relationships"`,
		})
	}
	for k := range root {
		if k == "tables" || k == "relationships" {
			continue
		}
		diags = append(diags, Diagnostic{
			Line: lineOfKey(content, k), Column: 1, Severity: "warning", Source: "antigravity",
			Message: fmt.Sprintf("unknown top-level key %q — only tables and relationships are allowed", k),
		})
	}
	if !hasTables || !hasRels {
		return diags
	}

	var tables []map[string]json.RawMessage
	if err := json.Unmarshal(tablesRaw, &tables); err != nil {
		diags = append(diags, Diagnostic{
			Line: lineOfKey(content, "tables"), Column: 1, Severity: "error", Source: "antigravity",
			Message: `"tables" must be a JSON array of table objects`,
		})
		return diags
	}
	var relationships []map[string]any
	if err := json.Unmarshal(relsRaw, &relationships); err != nil {
		diags = append(diags, Diagnostic{
			Line: lineOfKey(content, "relationships"), Column: 1, Severity: "error", Source: "antigravity",
			Message: `"relationships" must be a JSON array of relationship objects`,
		})
		return diags
	}

	tableCols := map[string]map[string]colInfo{}
	tableOrder := make([]string, 0, len(tables))

	for ti, t := range tables {
		name := rawString(t["name"])
		line := lineOfNeedle(content, fmt.Sprintf(`"name": "%s"`, name))
		if name == "" {
			diags = append(diags, Diagnostic{
				Line: lineOfKey(content, "tables"), Column: 1, Severity: "error", Source: "antigravity",
				Message: fmt.Sprintf("tables[%d]: missing string \"name\"", ti),
			})
			continue
		}
		if !snakeNameRe.MatchString(name) {
			diags = append(diags, Diagnostic{
				Line: line, Column: 1, Severity: "warning", Source: "antigravity",
				Message: fmt.Sprintf("table %q should be snake_case", name),
			})
		}
		if _, exists := tableCols[name]; exists {
			diags = append(diags, Diagnostic{
				Line: line, Column: 1, Severity: "error", Source: "antigravity",
				Message: fmt.Sprintf("duplicate table name %q", name),
			})
		}
		cols := map[string]colInfo{}
		tableCols[name] = cols
		tableOrder = append(tableOrder, name)

		for _, forbidden := range []string{"position", "icon"} {
			if _, ok := t[forbidden]; ok {
				diags = append(diags, Diagnostic{
					Line: line, Column: 1, Severity: "warning", Source: "antigravity",
					Message: fmt.Sprintf("table %q: omit %q — preview owns layout/icons", name, forbidden),
				})
			}
		}
		if _, ok := t["id"]; ok {
			diags = append(diags, Diagnostic{
				Line: line, Column: 1, Severity: "warning", Source: "antigravity",
				Message: fmt.Sprintf("table %q: omit opaque \"id\" — use name only", name),
			})
		}

		var columns []map[string]any
		if raw, ok := t["columns"]; !ok {
			diags = append(diags, Diagnostic{
				Line: line, Column: 1, Severity: "error", Source: "antigravity",
				Message: fmt.Sprintf("table %q: missing \"columns\" array", name),
			})
		} else if err := json.Unmarshal(raw, &columns); err != nil {
			diags = append(diags, Diagnostic{
				Line: line, Column: 1, Severity: "error", Source: "antigravity",
				Message: fmt.Sprintf("table %q: \"columns\" must be an array", name),
			})
		} else if len(columns) == 0 {
			diags = append(diags, Diagnostic{
				Line: line, Column: 1, Severity: "error", Source: "antigravity",
				Message: fmt.Sprintf("table %q: columns array is empty", name),
			})
		} else {
			hasPK := false
			for ci, c := range columns {
				cname, _ := c["name"].(string)
				colLine := lineOfNeedle(content, fmt.Sprintf(`"name": "%s"`, cname))
				if cname == "" {
					diags = append(diags, Diagnostic{
						Line: line, Column: 1, Severity: "error", Source: "antigravity",
						Message: fmt.Sprintf("table %q columns[%d]: missing string \"name\"", name, ci),
					})
					continue
				}
				if !snakeNameRe.MatchString(cname) {
					diags = append(diags, Diagnostic{
						Line: colLine, Column: 1, Severity: "warning", Source: "antigravity",
						Message: fmt.Sprintf("%s.%s should be snake_case", name, cname),
					})
				}
				if _, dup := cols[cname]; dup {
					diags = append(diags, Diagnostic{
						Line: colLine, Column: 1, Severity: "error", Source: "antigravity",
						Message: fmt.Sprintf("duplicate column %s.%s", name, cname),
					})
				}
				ctype, _ := c["type"].(string)
				if strings.TrimSpace(ctype) == "" {
					diags = append(diags, Diagnostic{
						Line: colLine, Column: 1, Severity: "error", Source: "antigravity",
						Message: fmt.Sprintf("%s.%s: missing \"type\"", name, cname),
					})
				} else if strings.ToUpper(ctype) == ctype && strings.Contains(ctype, " ") {
					diags = append(diags, Diagnostic{
						Line: colLine, Column: 1, Severity: "warning", Source: "antigravity",
						Message: fmt.Sprintf("%s.%s: prefer lowercase tokens (got %q)", name, cname, ctype),
					})
				} else if strings.HasPrefix(strings.ToLower(ctype), "enum") && !enumTypeRe.MatchString(ctype) {
					diags = append(diags, Diagnostic{
						Line: colLine, Column: 1, Severity: "error", Source: "antigravity",
						Message: fmt.Sprintf("%s.%s: enum type must look like enum('a','b')", name, cname),
					})
				}
				primary := asBool(c["primary"])
				nullable := asBool(c["nullable"])
				if primary {
					hasPK = true
					if nullable {
						diags = append(diags, Diagnostic{
							Line: colLine, Column: 1, Severity: "error", Source: "antigravity",
							Message: fmt.Sprintf("%s.%s: primary key cannot be nullable", name, cname),
						})
					}
				}
				for _, flag := range []string{"primary", "nullable", "unique", "array", "stored"} {
					if v, ok := c[flag]; ok && !isBoolish(v) {
						diags = append(diags, Diagnostic{
							Line: colLine, Column: 1, Severity: "error", Source: "antigravity",
							Message: fmt.Sprintf("%s.%s: %q must be a boolean", name, cname, flag),
						})
					}
				}
				if gv, ok := c["generated"]; ok {
					if _, isStr := gv.(string); !isStr {
						diags = append(diags, Diagnostic{
							Line: colLine, Column: 1, Severity: "error", Source: "antigravity",
							Message: fmt.Sprintf("%s.%s: \"generated\" must be a SQL expression string", name, cname),
						})
					} else if hasValue(c["default"]) {
						diags = append(diags, Diagnostic{
							Line: colLine, Column: 1, Severity: "warning", Source: "antigravity",
							Message: fmt.Sprintf("%s.%s: a generated column cannot also have a \"default\"", name, cname),
						})
					}
				}
				if cv, ok := c["comment"]; ok {
					if _, isStr := cv.(string); !isStr {
						diags = append(diags, Diagnostic{
							Line: colLine, Column: 1, Severity: "error", Source: "antigravity",
							Message: fmt.Sprintf("%s.%s: \"comment\" must be a string", name, cname),
						})
					}
				}
				cols[cname] = colInfo{nullable: nullable, primary: primary}
			}
			if !hasPK {
				diags = append(diags, Diagnostic{
					Line: line, Column: 1, Severity: "warning", Source: "antigravity",
					Message: fmt.Sprintf("table %q: no primary key — prefer a column named \"id\" with primary=true", name),
				})
			}
		}

		if raw, ok := t["indexes"]; ok {
			var indexes []map[string]any
			if err := json.Unmarshal(raw, &indexes); err != nil {
				diags = append(diags, Diagnostic{
					Line: line, Column: 1, Severity: "error", Source: "antigravity",
					Message: fmt.Sprintf("table %q: \"indexes\" must be an array", name),
				})
			} else {
				for _, idx := range indexes {
					icols, _ := idx["columns"].([]any)
					for _, ic := range icols {
						cn, _ := ic.(string)
						if cn != "" && !colExists(cols, cn) {
							diags = append(diags, Diagnostic{
								Line: line, Column: 1, Severity: "error", Source: "antigravity",
								Message: fmt.Sprintf("table %q: index references unknown column %q", name, cn),
							})
						}
					}
					if wv, ok := idx["where"]; ok {
						if _, isStr := wv.(string); !isStr {
							diags = append(diags, Diagnostic{
								Line: line, Column: 1, Severity: "error", Source: "antigravity",
								Message: fmt.Sprintf("table %q: index \"where\" must be a SQL predicate string", name),
							})
						}
					}
				}
			}
		}
	}

	fkCovered := map[string]bool{}
	for ri, r := range relationships {
		fromT, _ := r["from_table"].(string)
		fromC, _ := r["from_column"].(string)
		toT, _ := r["to_table"].(string)
		toC, _ := r["to_column"].(string)
		rline := lineOfNeedle(content, fmt.Sprintf(`"from_table": "%s"`, fromT))
		if fromT == "" || fromC == "" || toT == "" || toC == "" {
			diags = append(diags, Diagnostic{
				Line: lineOfKey(content, "relationships"), Column: 1, Severity: "error", Source: "antigravity",
				Message: fmt.Sprintf("relationships[%d]: need from_table, from_column, to_table, to_column", ri),
			})
			continue
		}
		fromCols, okFrom := tableCols[fromT]
		toCols, okTo := tableCols[toT]
		if !okFrom {
			diags = append(diags, Diagnostic{
				Line: rline, Column: 1, Severity: "error", Source: "antigravity",
				Message: fmt.Sprintf("relationship: unknown from_table %q", fromT),
			})
		} else if !colExists(fromCols, fromC) {
			diags = append(diags, Diagnostic{
				Line: rline, Column: 1, Severity: "error", Source: "antigravity",
				Message: fmt.Sprintf("relationship: unknown from_column %s.%s", fromT, fromC),
			})
		}
		if !okTo {
			diags = append(diags, Diagnostic{
				Line: rline, Column: 1, Severity: "error", Source: "antigravity",
				Message: fmt.Sprintf("relationship: unknown to_table %q", toT),
			})
		} else if !colExists(toCols, toC) {
			diags = append(diags, Diagnostic{
				Line: rline, Column: 1, Severity: "error", Source: "antigravity",
				Message: fmt.Sprintf("relationship: unknown to_column %s.%s", toT, toC),
			})
		}
		if typ, ok := r["type"].(string); ok && typ != "" {
			switch typ {
			case "1:1", "1:N", "N:M":
			default:
				diags = append(diags, Diagnostic{
					Line: rline, Column: 1, Severity: "error", Source: "antigravity",
					Message: fmt.Sprintf("relationship %s→%s: type must be 1:1|1:N|N:M (got %q)", fromT, toT, typ),
				})
			}
		}
		onDel, _ := r["on_delete"].(string)
		if onDel != "" {
			switch onDel {
			case "restrict", "cascade", "set-null":
			default:
				diags = append(diags, Diagnostic{
					Line: rline, Column: 1, Severity: "error", Source: "antigravity",
					Message: fmt.Sprintf("relationship %s→%s: on_delete must be restrict|cascade|set-null", fromT, toT),
				})
			}
			if onDel == "set-null" && okFrom && colExists(fromCols, fromC) && !fromCols[fromC].nullable {
				diags = append(diags, Diagnostic{
					Line: rline, Column: 1, Severity: "error", Source: "antigravity",
					Message: fmt.Sprintf("relationship %s.%s: on_delete=set-null requires nullable=true", fromT, fromC),
				})
			}
		}
		onUpd, _ := r["on_update"].(string)
		if onUpd != "" {
			switch onUpd {
			case "restrict", "cascade", "set-null":
			default:
				diags = append(diags, Diagnostic{
					Line: rline, Column: 1, Severity: "error", Source: "antigravity",
					Message: fmt.Sprintf("relationship %s→%s: on_update must be restrict|cascade|set-null", fromT, toT),
				})
			}
		}
		fkCovered[fromT+"."+fromC] = true
	}

	for _, tname := range tableOrder {
		for cname := range tableCols[tname] {
			if strings.HasSuffix(cname, "_id") && cname != "id" && !fkCovered[tname+"."+cname] {
				diags = append(diags, Diagnostic{
					Line: lineOfNeedle(content, fmt.Sprintf(`"name": "%s"`, cname)), Column: 1,
					Severity: "warning", Source: "antigravity",
					Message: fmt.Sprintf("%s.%s ends with _id but has no relationship entry", tname, cname),
				})
			}
		}
	}

	return diags
}

func colExists(cols map[string]colInfo, name string) bool {
	_, ok := cols[name]
	return ok
}

func rawString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return ""
}

func asBool(v any) bool {
	b, ok := v.(bool)
	return ok && b
}

func isBoolish(v any) bool {
	_, ok := v.(bool)
	return ok
}

// hasValue reports whether a JSON value is present and not null/"".
func hasValue(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(t) != ""
	default:
		return true
	}
}

func lineOfKey(content, key string) int {
	return lineOfNeedle(content, `"`+key+`"`)
}

func lineOfNeedle(content, needle string) int {
	if needle == `""` || needle == `"name": ""` {
		return 1
	}
	idx := strings.Index(content, needle)
	if idx < 0 {
		return 1
	}
	l, _ := lineColAt(content, idx)
	return l
}
