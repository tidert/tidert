package db

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
)

const liteNow = "strftime('%Y-%m-%dT%H:%M:%fZ','now')"

type liteStatement struct {
	sql   string
	order []int
	err   error
}

var liteCache sync.Map

func toSQLite(query string, args []any) (string, []any, error) {
	st := translated(query)
	if st.err != nil {
		return "", nil, st.err
	}
	out := make([]any, len(st.order))
	for i, n := range st.order {
		if n < 1 || n > len(args) {
			return "", nil, fmt.Errorf("sqlite: placeholder $%d without an argument", n)
		}
		v, err := liteArg(args[n-1])
		if err != nil {
			return "", nil, err
		}
		out[i] = v
	}
	return st.sql, out, nil
}

func translated(query string) liteStatement {
	if v, ok := liteCache.Load(query); ok {
		return v.(liteStatement)
	}
	st := translate(query)
	liteCache.Store(query, st)
	return st
}

var (
	reAdvisory    = regexp.MustCompile(`(?is)^\s*SELECT\s+pg_advisory(_xact)?_lock\s*\(.*\)\s*;?\s*$`)
	reForUpdate   = regexp.MustCompile(`(?i)\s+FOR\s+(UPDATE|SHARE)(\s+OF\s+\w+)?(\s+(SKIP\s+LOCKED|NOWAIT))?`)
	reAtTimeZone  = regexp.MustCompile(`(?i)\s+AT\s+TIME\s+ZONE\s+'UTC'`)
	reEpochCast   = regexp.MustCompile(`(?i)'epoch'\s*::\s*timestamptz`)
	reNowInterval = regexp.MustCompile(`(?i)NOW\(\)\s*([-+])\s*INTERVAL\s*'([^']+)'`)
	reNowMakeIntv = regexp.MustCompile(`(?i)NOW\(\)\s*([-+])\s*make_interval\(\s*(days|hours|mins|secs|months|weeks)\s*=>\s*\$(\d+)\s*\)`)
	reIntervalLit = regexp.MustCompile(`(?i)'([0-9]+\s+[a-z]+)'\s*::\s*interval`)
	reDefaultNow  = regexp.MustCompile(`(?i)\bDEFAULT\s+(NOW\(\)|CURRENT_TIMESTAMP)`)
	reNow         = regexp.MustCompile(`(?i)\bNOW\(\)|\bCURRENT_TIMESTAMP\b`)
	reCast        = regexp.MustCompile(`(?i)::\s*(double\s+precision|timestamp\s+with(out)?\s+time\s+zone|character\s+varying(\(\d+\))?|numeric\(\d+\s*,\s*\d+\)|"?[a-z_][a-z0-9_]*"?(\[\])?)`)
	reAnyParam    = regexp.MustCompile(`(?i)(=|<>|!=)\s*(ANY|ALL)\s*\(\s*\$(\d+)\s*(::\s*[a-z_]+(\[\])?)?\s*\)`)
	reDistinctNot = regexp.MustCompile(`(?i)\bIS\s+NOT\s+DISTINCT\s+FROM\b`)
	reDistinct    = regexp.MustCompile(`(?i)\bIS\s+DISTINCT\s+FROM\b`)
	reGreatest    = regexp.MustCompile(`(?i)\bGREATEST\s*\(`)
	reLeast       = regexp.MustCompile(`(?i)\bLEAST\s*\(`)
	reJSONBuild   = regexp.MustCompile(`(?i)\bjsonb?_build_object\s*\(`)
	reJSONObjAgg  = regexp.MustCompile(`(?i)\bjsonb?_object_agg\s*\(`)
	reJSONAgg     = regexp.MustCompile(`(?i)\b(jsonb?_agg|array_agg)\s*\(`)
	reILike       = regexp.MustCompile(`(?i)\bILIKE\b`)
	rePlaceholder = regexp.MustCompile(`\$(\d+)`)
	reUUID        = regexp.MustCompile(`(?i)\bgen_random_uuid\(\)`)
	rePgNotify    = regexp.MustCompile(`(?is)^\s*SELECT\s+pg_notify\s*\(`)
	reSetLocal    = regexp.MustCompile(`(?is)^\s*SET\s+(LOCAL\s+)?[a-z_.]+\s*(=|TO)`)
)

const liteUUID = "lower(hex(randomblob(4))||'-'||hex(randomblob(2))||'-4'||substr(hex(randomblob(2)),2)||'-'||substr('89ab',1+abs(random())%4,1)||substr(hex(randomblob(2)),2)||'-'||hex(randomblob(6)))"

func translate(query string) liteStatement {
	if reAdvisory.MatchString(query) || rePgNotify.MatchString(query) || reSetLocal.MatchString(query) {
		return liteStatement{}
	}
	var b strings.Builder
	var order []int
	err := eachCode(prePass(query), &b, func(code string) string {
		return rewriteCode(code)
	})
	if err != nil {
		return liteStatement{err: err}
	}
	q, err := rewriteCalls(b.String())
	if err != nil {
		return liteStatement{err: err}
	}
	var out strings.Builder
	_ = eachCode(q, &out, func(code string) string {
		return rePlaceholder.ReplaceAllStringFunc(code, func(m string) string {
			var n int
			fmt.Sscanf(m[1:], "%d", &n)
			order = append(order, n)
			return "?"
		})
	})
	return liteStatement{sql: out.String(), order: order}
}

var (
	reJSONText    = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_.]*)\s*#>>\s*'\{\}'`)
	reUpdateAlias = regexp.MustCompile(`(?i)\bUPDATE\s+([a-z_][a-z0-9_]*)\s+(?:AS\s+)?([a-z_][a-z0-9_]*)\s+SET\b`)
)

var reLateralElems = regexp.MustCompile(`(?i)CROSS\s+JOIN\s+LATERAL\s+jsonb?_array_elements(?:_text)?\(([^()]*)\)\s+AS\s+([a-z_][a-z0-9_]*)\(\s*value\s*\)`)

var reArrayLit = regexp.MustCompile(`(?i)\bARRAY\s*\[([^\]]*)\](\s*::\s*[a-z_]+\[\])?`)

func prePass(code string) string {
	code = reArrayLit.ReplaceAllString(code, "json_array($1)")
	code = reLateralElems.ReplaceAllString(code, "CROSS JOIN json_each($1) AS $2")
	code = reAtTimeZone.ReplaceAllString(code, "")
	code = reJSONText.ReplaceAllString(code, "($1 ->> '$$')")
	code = reUpdateAlias.ReplaceAllString(code, "UPDATE $1 AS $2 SET")
	code = reEpochCast.ReplaceAllString(code, "'1970-01-01T00:00:00.000Z'")
	code = reNowInterval.ReplaceAllStringFunc(code, func(m string) string {
		p := reNowInterval.FindStringSubmatch(m)
		return fmt.Sprintf("strftime('%%Y-%%m-%%dT%%H:%%M:%%fZ','now','%s%s')", p[1], strings.TrimSpace(p[2]))
	})
	code = reNowMakeIntv.ReplaceAllStringFunc(code, func(m string) string {
		p := reNowMakeIntv.FindStringSubmatch(m)
		unit := map[string]string{"days": "days", "hours": "hours", "mins": "minutes", "secs": "seconds", "months": "months", "weeks": "days"}[strings.ToLower(p[2])]
		amount := "$" + p[3]
		if strings.EqualFold(p[2], "weeks") {
			amount = "($" + p[3] + "*7)"
		}
		return fmt.Sprintf("strftime('%%Y-%%m-%%dT%%H:%%M:%%fZ','now','%s'||%s||' %s')", p[1], amount, unit)
	})
	return code
}

func rewriteCode(code string) string {
	code = reForUpdate.ReplaceAllString(code, "")
	code = reAtTimeZone.ReplaceAllString(code, "")
	code = reAnyParam.ReplaceAllStringFunc(code, func(m string) string {
		p := reAnyParam.FindStringSubmatch(m)
		not := ""
		if p[1] != "=" || strings.EqualFold(p[2], "ALL") {
			not = "NOT "
		}
		return fmt.Sprintf("%sIN (SELECT value FROM json_each($%s))", not, p[3])
	})
	code = reDefaultNow.ReplaceAllString(code, "DEFAULT ("+liteNow+")")
	code = reNow.ReplaceAllString(code, liteNow)
	code = reUUID.ReplaceAllString(code, liteUUID)
	code = reDistinctNot.ReplaceAllString(code, "IS")
	code = reDistinct.ReplaceAllString(code, "IS NOT")
	code = reGreatest.ReplaceAllString(code, "max(")
	code = reLeast.ReplaceAllString(code, "min(")
	code = reJSONBuild.ReplaceAllString(code, "json_object(")
	code = reJSONObjAgg.ReplaceAllString(code, "json_group_object(")
	code = reJSONAgg.ReplaceAllString(code, "json_group_array(")
	code = reILike.ReplaceAllString(code, "LIKE")
	return code
}

func eachCode(q string, b *strings.Builder, fn func(string) string) error {
	i := 0
	for i < len(q) {
		j := strings.IndexByte(q[i:], '\'')
		if j < 0 {
			b.WriteString(fn(q[i:]))
			return nil
		}
		code := q[i : i+j]
		start := i + j
		k := start + 1
		for {
			e := strings.IndexByte(q[k:], '\'')
			if e < 0 {
				return fmt.Errorf("sqlite: unterminated string literal in %q", oneLine(q))
			}
			k += e + 1
			if k < len(q) && q[k] == '\'' {
				k++
				continue
			}
			break
		}
		lit := q[start:k]
		rest := q[k:]
		if m := reIntervalLit.FindString(lit + rest); m != "" && strings.HasPrefix(lit+rest, m) {
			b.WriteString(fn(code))
			b.WriteString("'" + reIntervalLit.FindStringSubmatch(m)[1] + "'")
			i = k + len(m) - len(lit)
			continue
		}
		b.WriteString(fn(code))
		b.WriteString(lit)
		i = k
		if c := reCast.FindStringIndex(q[i:]); c != nil && c[0] == 0 {
			i += c[1]
		}
	}
	return nil
}

var reCall = regexp.MustCompile(`(?i)\b(date_trunc|extract|to_char|cardinality|split_part|position|substring|percentile_cont|percentile_disc|stddev_samp|array|unnest)\s*\(`)

var reWithinGroup = regexp.MustCompile(`(?i)^\s*WITHIN\s+GROUP\s*\(`)

func rewriteCalls(q string) (string, error) {
	for guard := 0; guard < 64; guard++ {
		loc := findCodeMatch(q, reCall)
		if loc == nil {
			break
		}
		name := strings.ToLower(strings.TrimSpace(strings.TrimRight(q[loc[0]:loc[1]], "(")))
		open := loc[1] - 1
		close, err := matchParen(q, open)
		if err != nil {
			return "", err
		}
		inner := q[open+1 : close]
		after := q[close+1:]
		if name == "unnest" {
			m := regexp.MustCompile(`(?i)^\s*AS\s+([a-z_][a-z0-9_]*)\s*\(([^)]*)\)`).FindStringSubmatch(after)
			if m == nil {
				return "", fmt.Errorf("sqlite: UNNEST without a column list")
			}
			arrays := splitTop(inner, ",")
			cols := strings.Split(m[2], ",")
			if len(arrays) != len(cols) {
				return "", fmt.Errorf("sqlite: UNNEST of %d arrays into %d columns", len(arrays), len(cols))
			}
			sel := make([]string, len(cols))
			for i, c := range cols {
				c = strings.TrimSpace(c)
				if i == 0 {
					sel[i] = "_u.value AS " + c
				} else {
					sel[i] = "json_extract(" + arrays[i] + ", '$['||_u.key||']') AS " + c
				}
			}
			rest := after[len(m[0]):]
			where := ""
			if regexp.MustCompile(`(?is)^\s*ON\s+CONFLICT`).MatchString(rest) {
				where = " WHERE true"
			}
			q = q[:loc[0]] + "(SELECT " + strings.Join(sel, ", ") + " FROM json_each(" + arrays[0] + ") AS _u) AS " + m[1] + where + rest
			continue
		}
		if name == "percentile_cont" || name == "percentile_disc" {
			wg := reWithinGroup.FindString(after)
			if wg == "" {
				return "", fmt.Errorf("sqlite: %s without WITHIN GROUP", name)
			}
			gOpen := close + 1 + len(wg) - 1
			gClose, err := matchParen(q, gOpen)
			if err != nil {
				return "", err
			}
			order := strings.TrimSpace(q[gOpen+1 : gClose])
			order = regexp.MustCompile(`(?i)^ORDER\s+BY\s+`).ReplaceAllString(order, "")
			order = regexp.MustCompile(`(?i)\s+(ASC|DESC)$`).ReplaceAllString(order, "")
			q = q[:loc[0]] + "gw_percentile(" + inner + ", json_group_array(" + order + "))" + q[gClose+1:]
			continue
		}
		castDate := false
		if m := regexp.MustCompile(`(?i)^\s*::\s*date\b`).FindString(after); m != "" {
			castDate = true
			after = after[len(m):]
		}
		repl, err := callSQLite(name, inner, castDate)
		if err != nil {
			return "", err
		}
		q = q[:loc[0]] + repl + after
	}
	return stripCasts(q), nil
}

func stripCasts(q string) string {
	var b strings.Builder
	_ = eachCode(q, &b, func(code string) string {
		return reCast.ReplaceAllString(code, "")
	})
	return b.String()
}

func findCodeMatch(q string, re *regexp.Regexp) []int {
	for i := 0; i < len(q); {
		end := strings.IndexByte(q[i:], '\'')
		if end < 0 {
			end = len(q)
		} else {
			end += i
		}
		if loc := re.FindStringIndex(q[i:end]); loc != nil {
			return []int{i + loc[0], i + loc[1]}
		}
		if end == len(q) {
			return nil
		}
		closing := strings.IndexByte(q[end+1:], '\'')
		if closing < 0 {
			return nil
		}
		i = end + 1 + closing + 1
	}
	return nil
}

func matchParen(q string, open int) (int, error) {
	depth := 0
	inLit := false
	for i := open; i < len(q); i++ {
		switch q[i] {
		case '\'':
			inLit = !inLit
		case '(':
			if !inLit {
				depth++
			}
		case ')':
			if !inLit {
				depth--
				if depth == 0 {
					return i, nil
				}
			}
		}
	}
	return 0, fmt.Errorf("sqlite: unbalanced parenthesis in %q", oneLine(q))
}

func splitTop(s string, sep string) []string {
	var parts []string
	depth, last := 0, 0
	inLit := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\'':
			inLit = !inLit
		case '(':
			if !inLit {
				depth++
			}
		case ')':
			if !inLit {
				depth--
			}
		default:
			if !inLit && depth == 0 && strings.HasPrefix(strings.ToUpper(s[i:]), sep) {
				parts = append(parts, strings.TrimSpace(s[last:i]))
				i += len(sep) - 1
				last = i + 1
			}
		}
	}
	return append(parts, strings.TrimSpace(s[last:]))
}

func callSQLite(name, inner string, castDate bool) (string, error) {
	switch name {
	case "date_trunc":
		args := splitTop(inner, ",")
		if len(args) != 2 {
			return "", fmt.Errorf("sqlite: date_trunc(%s)", inner)
		}
		unit := strings.ToLower(strings.Trim(args[0], "' "))
		x := args[1]
		var mods string
		switch unit {
		case "month":
			mods = "'start of month'"
		case "year":
			mods = "'start of year'"
		case "week":
			mods = "'-6 days','weekday 1'"
		case "day":
			mods = ""
		case "hour":
			if castDate {
				return "date(" + x + ")", nil
			}
			return "strftime('%Y-%m-%dT%H:00:00.000Z'," + x + ")", nil
		default:
			return "", fmt.Errorf("sqlite: date_trunc unit %q", unit)
		}
		if castDate {
			if mods == "" {
				return "date(" + x + ")", nil
			}
			return "date(" + x + "," + mods + ")", nil
		}
		if mods == "" {
			return "strftime('%Y-%m-%dT00:00:00.000Z'," + x + ")", nil
		}
		return "strftime('%Y-%m-%dT00:00:00.000Z'," + x + "," + mods + ")", nil
	case "extract":
		parts := splitTop(inner, " FROM ")
		if len(parts) != 2 {
			return "", fmt.Errorf("sqlite: extract(%s)", inner)
		}
		field, x := strings.ToUpper(strings.TrimSpace(parts[0])), parts[1]
		switch field {
		case "DOW":
			return "CAST(strftime('%w'," + x + ") AS INTEGER)", nil
		case "HOUR":
			return "CAST(strftime('%H'," + x + ") AS INTEGER)", nil
		case "DAY":
			return "CAST(strftime('%d'," + x + ") AS INTEGER)", nil
		case "EPOCH":
			return "((julianday(" + x + ")-2440587.5)*86400.0)", nil
		}
		return "", fmt.Errorf("sqlite: extract field %q", field)
	case "to_char":
		args := splitTop(inner, ",")
		if len(args) != 2 {
			return "", fmt.Errorf("sqlite: to_char(%s)", inner)
		}
		f := strings.Trim(args[1], "'")
		r := strings.NewReplacer(`"T"`, "T", `"Z"`, "Z", "YYYY", "%Y", "MM", "%m", "DD", "%d", "HH24", "%H", "MI", "%M", "SS", "%S")
		return "strftime('" + r.Replace(f) + "'," + args[0] + ")", nil
	case "stddev_samp":
		x := "(" + inner + ")"
		return "(CASE WHEN COUNT(" + x + ") > 1 THEN sqrt(max(0, (SUM(" + x + "*" + x + ") - SUM(" + x + ")*SUM(" + x + ")*1.0/COUNT(" + x + ")) / (COUNT(" + x + ")-1))) END)", nil
	case "array":
		sel := strings.TrimSpace(inner)
		m := regexp.MustCompile(`(?is)^SELECT\s+(DISTINCT\s+)?(.+?)\s+FROM\s`).FindStringSubmatch(sel)
		if m == nil {
			return "", fmt.Errorf("sqlite: ARRAY(%s)", oneLine(inner))
		}
		col := m[2]
		if i := strings.LastIndex(strings.ToUpper(col), " AS "); i >= 0 {
			col = col[i+4:]
		} else if i := strings.LastIndex(col, "."); i >= 0 {
			col = col[i+1:]
		}
		return "(SELECT json_group_array(_arr." + strings.TrimSpace(col) + ") FROM (" + sel + ") AS _arr)", nil
	case "cardinality":
		return "json_array_length(" + inner + ")", nil
	case "split_part":
		return "", fmt.Errorf("sqlite: split_part is not translated")
	case "position":
		parts := splitTop(inner, " IN ")
		if len(parts) != 2 {
			return "", fmt.Errorf("sqlite: position(%s)", inner)
		}
		return "instr(" + parts[1] + "," + parts[0] + ")", nil
	case "substring":
		parts := splitTop(inner, " FROM ")
		if len(parts) == 2 {
			fl := splitTop(parts[1], " FOR ")
			if len(fl) == 2 {
				return "substr(" + parts[0] + "," + fl[0] + "," + fl[1] + ")", nil
			}
			return "substr(" + parts[0] + "," + parts[1] + ")", nil
		}
		return "substr(" + inner + ")", nil
	}
	return "", fmt.Errorf("sqlite: no translation for %s", name)
}

func isWordByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}
