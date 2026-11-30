package bigtable

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// defaultPageSize mirrors the real API's max-allowed page size when
// PageSize is 0 or negative.
const defaultPageSize = 100

var filterField = regexp.MustCompile(`^\s*([a-z_][a-z0-9_]*)\s*(.*)$`)

// ---- filtering / ordering / pagination ---------------------------------------

// filterBackups evaluates a best-effort filter over the real API's field set
// (name, source_table, state, start_time, end_time, expire_time, size_bytes).
// Only top-level AND terms are understood; quoted values mean exact match,
// unquoted string values mean substring containment. Anything else is an
// INVALID_ARGUMENT rather than a silent wrong answer.
func filterBackups(rec *backupRecord, filter string) (bool, error) {
	expr := strings.TrimSpace(filter)
	if expr == "" {
		return true, nil
	}
	if hasUnsupportedOp(expr) {
		return false, errInvalidArgument("unsupported filter expression %q", expr)
	}
	for _, term := range splitAnd(expr) {
		term = strings.TrimSpace(term)
		if term == "" {
			continue
		}
		ok, err := matchTerm(rec, term)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

// hasUnsupportedOp reports whether the top level of the expression uses OR or
// NOT, which we do not support. Quoted values are ignored.
func hasUnsupportedOp(expr string) bool {
	inQuotes := false
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		if c == '"' {
			inQuotes = !inQuotes
			continue
		}
		if !inQuotes && i+4 <= len(expr) && strings.EqualFold(expr[i:i+4], " or ") {
			return true
		}
		if !inQuotes && i+5 <= len(expr) && strings.EqualFold(expr[i:i+5], " not ") {
			return true
		}
	}
	return false
}

func splitAnd(expr string) []string {
	var out []string
	start := 0
	inQuotes := false
	i := 0
	for i < len(expr) {
		c := expr[i]
		if c == '"' {
			inQuotes = !inQuotes
			i++
			continue
		}
		if !inQuotes && i+5 <= len(expr) && strings.EqualFold(expr[i:i+5], " and ") {
			out = append(out, expr[start:i])
			start = i + 5
			i += 5
			continue
		}
		i++
	}
	out = append(out, expr[start:])
	return out
}

// matchTerm evaluates one filter term like `name:howl`, `size_bytes > 100` or
// `expire_time < "2026-12-01T00:00:00Z"`.
func matchTerm(rec *backupRecord, term string) (bool, error) {
	m := filterField.FindStringSubmatch(term)
	if m == nil {
		return false, errInvalidArgument("unsupported filter expression %q", term)
	}
	field, rest := m[1], strings.TrimSpace(m[2])
	op := ":"
	for _, o := range []string{">=", "<=", "!=", "=", ":", "<", ">"} {
		if strings.HasPrefix(rest, o) {
			op = o
			rest = strings.TrimSpace(rest[len(o):])
			break
		}
	}
	value := strings.TrimSpace(rest)
	if value == "" {
		return false, errInvalidArgument("empty value in filter term %q", term)
	}
	quoted := false
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		quoted = true
		value = value[1 : len(value)-1]
	}
	return matchField(rec, field, value, op, quoted)
}

func matchField(rec *backupRecord, field, value, op string, quoted bool) (bool, error) {
	switch field {
	case fieldName:
		return stringMatch(rec.Name, value, op, quoted), nil
	case fieldSourceTable:
		return stringMatch(rec.SourceTable, value, op, quoted), nil
	case fieldState:
		return stringMatch(rec.State, value, ":", false), nil
	case fieldSizeBytes:
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return false, errInvalidArgument("invalid size_bytes value %q", value)
		}
		return cmpInt(rec.SizeBytes, n, op), nil
	case fieldStartTime, fieldEndTime, fieldExpireTime:
		ts, err := time.Parse(time.RFC3339, value)
		if err != nil {
			return false, errInvalidArgument("invalid timestamp %q in filter term", value)
		}
		return cmpInt(recTimestamp(rec, field), ts.UnixMicro(), op), nil
	}
	return false, errInvalidArgument("unsupported filter field %q", field)
}

func recTimestamp(rec *backupRecord, field string) int64 {
	switch field {
	case fieldStartTime:
		return rec.StartTime
	case fieldEndTime:
		return rec.EndTime
	case fieldExpireTime:
		return rec.ExpireTime
	}
	return 0
}

// stringMatch applies the real API's filter semantics: a quoted value means
// exact equality, otherwise the string field contains the value (or the
// explicit operator).
func stringMatch(s, value, op string, quoted bool) bool {
	if quoted {
		return stringEq(s, value, op)
	}
	if op == ":" || op == "=" {
		return strings.Contains(s, value)
	}
	return stringEq(s, value, op)
}

func stringEq(s, value, op string) bool {
	switch op {
	case "=", ":", "":
		return s == value
	case "!=":
		return s != value
	case "<":
		return s < value
	case "<=":
		return s <= value
	case ">":
		return s > value
	case ">=":
		return s >= value
	}
	return false
}

func cmpInt(a, b int64, op string) bool {
	switch op {
	case "=", ":", "":
		return a == b
	case "!=":
		return a != b
	case "<":
		return a < b
	case "<=":
		return a <= b
	case ">":
		return a > b
	case ">=":
		return a >= b
	}
	return false
}

// filter and OrderBy field names shared by the matcher and the sorter.
const (
	fieldName        = "name"
	fieldSourceTable = "source_table"
	fieldState       = "state"
	fieldExpireTime  = "expire_time"
	fieldStartTime   = "start_time"
	fieldEndTime     = "end_time"
	fieldSizeBytes   = "size_bytes"
)

// sortSpec describes one ordering expression.
type sortSpec struct {
	field string
	desc  bool
}

// parseOrderBy is best-effort: an unsupported field is ignored and falls back
// to name ordering.
func parseOrderBy(orderBy string) sortSpec {
	expr := strings.ToLower(strings.TrimSpace(orderBy))
	desc := false
	if strings.HasSuffix(expr, " desc") {
		desc = true
		expr = strings.TrimSuffix(expr, " desc")
	} else if strings.HasSuffix(expr, " asc") {
		expr = strings.TrimSuffix(expr, " asc")
	}
	field := strings.Join(strings.Fields(expr), " ")
	switch field {
	case fieldName, fieldSourceTable, fieldExpireTime, fieldStartTime, fieldEndTime, fieldSizeBytes, fieldState:
		return sortSpec{field: field, desc: desc}
	}
	return sortSpec{field: fieldName, desc: false}
}

func sortRecords(records []*backupRecord, spec sortSpec) {
	sort.Slice(records, func(i, j int) bool {
		a, b := records[i], records[j]
		var cmp int
		switch spec.field {
		case fieldName:
			cmp = strings.Compare(a.Name, b.Name)
		case fieldSourceTable:
			cmp = strings.Compare(a.SourceTable, b.SourceTable)
		case fieldState:
			cmp = strings.Compare(a.State, b.State)
		case fieldExpireTime:
			cmp = cmpInt2(a.ExpireTime, b.ExpireTime)
		case fieldStartTime:
			cmp = cmpInt2(a.StartTime, b.StartTime)
		case fieldEndTime:
			cmp = cmpInt2(a.EndTime, b.EndTime)
		case fieldSizeBytes:
			cmp = cmpInt2(a.SizeBytes, b.SizeBytes)
		}
		if spec.desc {
			return cmp > 0
		}
		return cmp < 0
	})
}

func cmpInt2(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// paginate applies the page size and the opaque offset token. A corrupt token
// is an INVALID_ARGUMENT rather than a silent reset.
func paginate(records []*backupRecord, pageSize int32, pageToken string) ([]*backupRecord, string, error) {
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	offset := 0
	if pageToken != "" {
		n, err := strconv.Atoi(strings.TrimPrefix(pageToken, "offset:"))
		if err != nil || n < 0 {
			return nil, "", errInvalidArgument("invalid page token %q", pageToken)
		}
		offset = n
	}
	if offset >= len(records) {
		return nil, "", nil
	}
	end := offset + int(pageSize)
	if end > len(records) {
		end = len(records)
	}
	next := ""
	if end < len(records) {
		next = "offset:" + strconv.Itoa(end)
	}
	return records[offset:end], next, nil
}
