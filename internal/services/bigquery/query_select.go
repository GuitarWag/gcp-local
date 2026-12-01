package bigquery

import (
	"regexp"
	"strings"
)

var (
	quotedStringLit = regexp.MustCompile(`^'([^']|'')*'$|^"([^"]|"")*"$`)
	integerLiteral  = regexp.MustCompile(`^-?[0-9]+$`)
	floatLiteral    = regexp.MustCompile(`^-?(?:[0-9]+\.[0-9]*|\.[0-9]+|[0-9]+)(?:[eE][+-]?[0-9]+)?$`)
)

// selectListItems returns the top-level items of the first depth-0 SELECT
// list in q, with a leading DISTINCT stripped. Returns nil when no SELECT
// is found.
func selectListItems(q string) []string {
	raw, ok := selectListSpan(q)
	if !ok {
		return nil
	}
	raw = strings.TrimSpace(stripLeadingDistinct(raw))
	if raw == "" {
		return nil
	}
	_, args, ok := splitTopLevelArgs("("+raw+")", 0)
	if !ok || len(args) == 0 {
		return nil
	}
	return args
}

// findTopLevelKeyword returns the index of the first depth-0, word-bounded
// occurrence of kw in s at or after start, or -1. Quoted regions and
// parenthesised subexpressions are skipped.
func findTopLevelKeyword(s string, start int, kw string) int {
	depth := 0
	inSingle, inDouble, inBacktick := false, false, false
	for i := start; i < len(s); i++ {
		c := s[i]
		switch {
		case inSingle:
			if c == '\'' {
				inSingle = false
			}
			continue
		case inDouble:
			if c == '"' {
				inDouble = false
			}
			continue
		case inBacktick:
			if c == '`' {
				inBacktick = false
			}
			continue
		case c == '\'':
			inSingle = true
			continue
		case c == '"':
			inDouble = true
			continue
		case c == '`':
			inBacktick = true
			continue
		case c == '(':
			depth++
		case c == ')':
			depth--
		}
		if depth == 0 && keywordAt(s, i, kw) {
			return i
		}
	}
	return -1
}

// keywordAt reports whether the keyword kw starts at s[i] and is not part
// of a longer identifier.
func keywordAt(s string, i int, kw string) bool {
	if i+len(kw) > len(s) || !strings.EqualFold(s[i:i+len(kw)], kw) {
		return false
	}
	before := i == 0 || !isIdentChar(s[i-1])
	after := i+len(kw) == len(s) || !isIdentChar(s[i+len(kw)])
	return before && after
}

// selectListSpan returns the text between the first depth-0 SELECT keyword
// and the first depth-0 FROM, or to the end of the query when there is no
// FROM.
func selectListSpan(q string) (string, bool) {
	sel := findTopLevelKeyword(q, 0, "SELECT")
	if sel < 0 {
		return "", false
	}
	body := q[sel+len("SELECT"):]
	if f := findTopLevelKeyword(body, 0, "FROM"); f >= 0 {
		body = body[:f]
	}
	return body, true
}

// stripLeadingDistinct removes a leading DISTINCT keyword, if present.
func stripLeadingDistinct(s string) string {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	if len(s)-i >= 8 && strings.EqualFold(s[i:i+8], "DISTINCT") && (i+8 >= len(s) || !isIdentChar(s[i+8])) {
		i += 8
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		return s[i:]
	}
	return s
}

// normalizeSelectKey makes a column name or expression comparable across
// SQLite and the SELECT list: spaces removed, case folded.
func normalizeSelectKey(s string) string {
	return strings.ToUpper(strings.Join(strings.Fields(s), ""))
}

func isIdentChar(c byte) bool {
	return c == '_' || ('0' <= c && c <= '9') || ('A' <= c && c <= 'Z') || ('a' <= c && c <= 'z')
}

// splitSelectAlias splits one SELECT-list item into its expression text and
// the alias after a top-level AS keyword. The alias may be backtick- or
// double-quoted and is stripped.
func splitSelectAlias(item string) (expr, alias string) {
	i := findTopLevelKeyword(item, 0, "AS")
	if i < 0 {
		return strings.TrimSpace(item), ""
	}
	expr = strings.TrimSpace(item[:i])
	alias = strings.Trim(strings.TrimSpace(item[i+2:]), "`\"")
	return expr, alias
}

// selectColumnTypes maps normalized column names (the expression text for
// unaliased columns, the alias for aliased ones) to the BigQuery type inferred
// from the SELECT-list expression.
func selectColumnTypes(q string, fieldType map[string]string) map[string]string {
	items := selectListItems(q)
	if len(items) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, item := range items {
		expr, alias := splitSelectAlias(item)
		t := inferSelectType(expr, fieldType)
		if key := normalizeSelectKey(expr); key != "" {
			out[key] = t
		}
		if alias != "" {
			if key := normalizeSelectKey(alias); key != "" {
				out[key] = t
			}
		}
	}
	return out
}

// inferSelectType resolves the BigQuery type of one SELECT-list expression.
func inferSelectType(expr string, fieldType map[string]string) string {
	e := strings.TrimSpace(expr)
	if e == "" {
		return bqTypeString
	}
	if quotedStringLit.MatchString(e) {
		return bqTypeString
	}
	if integerLiteral.MatchString(e) {
		return bqTypeInteger
	}
	if floatLiteral.MatchString(e) {
		return bqTypeFloat
	}
	upper := strings.ToUpper(e)
	if i := strings.Index(upper, "("); i > 0 {
		fn := strings.ToUpper(strings.TrimSpace(e[:i]))
		inner := strings.TrimSpace(e[i+1:])
		if strings.HasSuffix(inner, ")") {
			inner = strings.TrimSpace(inner[:len(inner)-1])
		}
		switch fn {
		case "COUNT":
			return bqTypeInteger
		case "AVG":
			return bqTypeFloat
		case "SUM":
			return inferOperandType(inner, fieldType, false)
		case "MIN", "MAX":
			return inferOperandType(inner, fieldType, true)
		}
	}
	return bqTypeString
}

// inferOperandType resolves the type of a bare operand. Boolean is only
// honoured for MIN/MAX.
func inferOperandType(operand string, fieldType map[string]string, allowBool bool) string {
	x := strings.TrimSpace(strings.Trim(operand, "`\""))
	if i := strings.LastIndex(x, "."); i >= 0 {
		x = x[i+1:]
	}
	bt, ok := fieldType[x]
	if !ok {
		return bqTypeString
	}
	switch strings.ToUpper(bt) {
	case bqTypeInteger, "INT":
		return bqTypeInteger
	case sqliteTypeReal, bqTypeFloat, "DOUBLE":
		return bqTypeFloat
	case bqTypeBoolean:
		if allowBool {
			return bqTypeBoolean
		}
		return bqTypeString
	}
	return bqTypeString
}
