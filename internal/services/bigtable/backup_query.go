package bigtable

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const defaultPageSize = 100

// stateField names the backup "state" filter field on the query side.
const stateField = "state"

var (
	termRe = regexp.MustCompile(`(?i)^([a-z_][a-z0-9_]*)\s*(>=|<=|!=|[=:<>])\s*(.*)$`)
	andRe  = regexp.MustCompile(`(?i)\s*AND\s*`)
)

// filterBackups: best-effort AND of simple "field op value" terms. Quoting,
// OR/NOT/parens and unknown fields are INVALID_ARGUMENT, not silent filters.
func filterBackups(rec *backupRecord, filter string) (bool, error) {
	expr := strings.TrimSpace(filter)
	if expr == "" {
		return true, nil
	}
	upper := " " + strings.ToUpper(expr) + " "
	if strings.Contains(upper, "()") || strings.Contains(upper, " OR ") || strings.Contains(upper, " NOT ") {
		return false, errInvalidArgument("unsupported filter expression %q", expr)
	}
	for _, term := range andRe.Split(expr, -1) {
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

func matchTerm(rec *backupRecord, term string) (bool, error) {
	m := termRe.FindStringSubmatch(term)
	if m == nil {
		return false, errInvalidArgument("unsupported filter term %q", term)
	}
	field, op, value := strings.ToLower(m[1]), m[2], strings.TrimSpace(m[3])
	if value == "" {
		return false, errInvalidArgument("empty value in filter term %q", term)
	}
	switch field {
	case "name", "source_table", stateField:
		if op == "<" || op == "<=" || op == ">" || op == ">=" {
			return false, errInvalidArgument("unsupported operator %q for field %q", op, field)
		}
		var s string
		switch field {
		case "name":
			s = rec.Name
		case "source_table":
			s = rec.SourceTable
		case stateField:
			s = rec.State
		}
		switch op {
		case ":":
			return strings.Contains(s, value), nil
		case "=":
			return s == value, nil
		case "!=":
			return s != value, nil
		}
		return false, errInvalidArgument("unsupported operator %q for field %q", op, field)
	case "size_bytes":
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return false, errInvalidArgument("invalid size_bytes value %q", value)
		}
		c := intCmp(rec.SizeBytes, n)
		switch op {
		case "=", ":", "":
			return c == 0, nil
		case "!=":
			return c != 0, nil
		case "<":
			return c < 0, nil
		case "<=":
			return c <= 0, nil
		case ">":
			return c > 0, nil
		case ">=":
			return c >= 0, nil
		}
	}
	return false, errInvalidArgument("unsupported filter field %q", field)
}

func intCmp(a, b int64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// sortRecords: best-effort name ordering. OrderBy is not honoured; every
// value is ignored and backups come back sorted by name.
func sortRecords(records []*backupRecord) {
	sort.Slice(records, func(i, j int) bool {
		return records[i].Name < records[j].Name
	})
}

// paginate: offset-token pagination; a corrupt token is INVALID_ARGUMENT.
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
