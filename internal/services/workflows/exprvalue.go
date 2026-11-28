// Value helpers shared by the expression evaluator and parser.
package workflows

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// stringForm renders a value for string interpolation.
func stringForm(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case float64:
		return formatNumber(t)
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
		return "null"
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
	f, ok := v.(float64)
	return f, ok
}

// wholeInt converts a whole-number float64 to int64.
func wholeInt(f float64) (int64, bool) {
	if f != math.Trunc(f) || f >= 9.22e18 || f <= -9.22e18 {
		return 0, false
	}
	return int64(f), true
}

// truthy applies the null/false/0/"" falsiness rule.
func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t != ""
	default:
		return true
	}
}

func equals(l, r any) bool {
	if l == nil || r == nil {
		return l == nil && r == nil
	}
	switch lv := l.(type) {
	case float64:
		rf, ok := r.(float64)
		return ok && lv == rf
	case string:
		rs, ok := r.(string)
		return ok && lv == rs
	case bool:
		rb, ok := r.(bool)
		return ok && lv == rb
	}
	return reflect.DeepEqual(l, r)
}
