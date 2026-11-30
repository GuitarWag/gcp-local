package workflows

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

func stringForm(v any) string {
	if f, ok := toNumber(v); ok {
		return formatNumber(f)
	}
	switch t := v.(type) {
	case nil:
		return kwNull
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case []any:
		return formatSeq(t)
	case map[string]any:
		return formatMap(t)
	default:
		return fmt.Sprintf("%v", t)
	}
}

func formatNumber(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

func formatSeq(items []any) string {
	parts := make([]string, len(items))
	for i, v := range items {
		parts[i] = stringForm(v)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func formatMap(m map[string]any) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+": "+stringForm(m[k]))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func typeName(v any) string {
	switch v.(type) {
	case nil:
		return kwNull
	case bool:
		return "boolean"
	case float64:
		return "number"
	case string:
		return "string"
	case []any:
		return "list"
	case map[string]any:
		return "map"
	default:
		return fmt.Sprintf("%T", v)
	}
}

func toNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint8:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	default:
		return 0, false
	}
}

func wholeInt(f float64) (int64, bool) {
	if f != math.Trunc(f) || f >= 9.22e18 || f <= -9.22e18 {
		return 0, false
	}
	return int64(f), true
}

func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	}
	if f, ok := toNumber(v); ok {
		return f != 0
	}
	return true
}

func equals(l, r any) bool {
	if l == nil || r == nil {
		return l == nil && r == nil
	}
	if lf, lok := toNumber(l); lok {
		rf, rok := toNumber(r)
		return rok && lf == rf
	}
	switch lv := l.(type) {
	case string:
		rs, ok := r.(string)
		return ok && lv == rs
	case bool:
		rb, ok := r.(bool)
		return ok && lv == rb
	}
	return reflect.DeepEqual(l, r)
}
