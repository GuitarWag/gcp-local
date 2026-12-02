package firestore

import (
	"bytes"
	"fmt"
	"math"
	"strings"

	pb "cloud.google.com/go/firestore/apiv1/firestorepb"
)

// RunQuery rejects where clauses (review-accepted behaviour), while
// RunAggregationQuery must honor them. allowWhere selects the clause set.
func filterMatches(d *storedDoc, f *pb.StructuredQuery_Filter) (bool, error) {
	switch t := f.GetFilterType().(type) {
	case *pb.StructuredQuery_Filter_CompositeFilter:
		return compositeFilterMatches(d, t.CompositeFilter)
	case *pb.StructuredQuery_Filter_FieldFilter:
		return fieldFilterMatches(d, t.FieldFilter)
	case *pb.StructuredQuery_Filter_UnaryFilter:
		return unaryFilterMatches(d, t.UnaryFilter)
	default:
		return false, fmt.Errorf("unsupported structured query clause")
	}
}

func compositeFilterMatches(d *storedDoc, cf *pb.StructuredQuery_CompositeFilter) (bool, error) {
	switch cf.GetOp() {
	case pb.StructuredQuery_CompositeFilter_AND:
		for _, sub := range cf.GetFilters() {
			ok, err := filterMatches(d, sub)
			if err != nil {
				return false, err
			}
			if !ok {
				return false, nil
			}
		}
		return true, nil
	case pb.StructuredQuery_CompositeFilter_OR:
		for _, sub := range cf.GetFilters() {
			ok, err := filterMatches(d, sub)
			if err != nil {
				return false, err
			}
			if ok {
				return true, nil
			}
		}
		return false, nil
	default:
		return false, fmt.Errorf("unsupported structured query clause")
	}
}

func fieldFilterMatches(d *storedDoc, ff *pb.StructuredQuery_FieldFilter) (bool, error) {
	v := valueAtFieldPath(d, ff.GetField().GetFieldPath())
	if v == nil {
		return false, nil
	}
	filter := storedValueFromProto(ff.GetValue())
	switch ff.GetOp() {
	case pb.StructuredQuery_FieldFilter_EQUAL:
		return storedValuesEqual(*v, filter), nil
	case pb.StructuredQuery_FieldFilter_NOT_EQUAL:
		return !storedValuesEqual(*v, filter), nil
	case pb.StructuredQuery_FieldFilter_LESS_THAN,
		pb.StructuredQuery_FieldFilter_LESS_THAN_OR_EQUAL,
		pb.StructuredQuery_FieldFilter_GREATER_THAN,
		pb.StructuredQuery_FieldFilter_GREATER_THAN_OR_EQUAL:
		c, ok := compareStoredValues(*v, filter)
		if !ok {
			return false, nil
		}
		switch ff.GetOp() {
		case pb.StructuredQuery_FieldFilter_LESS_THAN:
			return c < 0, nil
		case pb.StructuredQuery_FieldFilter_LESS_THAN_OR_EQUAL:
			return c <= 0, nil
		case pb.StructuredQuery_FieldFilter_GREATER_THAN:
			return c > 0, nil
		default:
			return c >= 0, nil
		}
	case pb.StructuredQuery_FieldFilter_IN:
		return listContains(filter, *v), nil
	case pb.StructuredQuery_FieldFilter_NOT_IN:
		return !listContains(filter, *v), nil
	case pb.StructuredQuery_FieldFilter_ARRAY_CONTAINS:
		return arrayContains(*v, filter), nil
	case pb.StructuredQuery_FieldFilter_ARRAY_CONTAINS_ANY:
		return arrayContainsAny(*v, filter), nil
	default:
		return false, fmt.Errorf("unsupported structured query clause")
	}
}

func unaryFilterMatches(d *storedDoc, uf *pb.StructuredQuery_UnaryFilter) (bool, error) {
	v := valueAtFieldPath(d, uf.GetField().GetFieldPath())
	if v == nil {
		return false, nil
	}
	switch uf.GetOp() {
	case pb.StructuredQuery_UnaryFilter_IS_NAN:
		return v.Kind == kindDouble && math.IsNaN(v.Double), nil
	case pb.StructuredQuery_UnaryFilter_IS_NOT_NAN:
		return !(v.Kind == kindDouble && math.IsNaN(v.Double)), nil
	case pb.StructuredQuery_UnaryFilter_IS_NULL:
		return v.Kind == kindNull, nil
	case pb.StructuredQuery_UnaryFilter_IS_NOT_NULL:
		return v.Kind != kindNull, nil
	default:
		return false, fmt.Errorf("unsupported structured query clause")
	}
}

func numericStored(v storedValue) (float64, bool) {
	switch v.Kind {
	case kindInt:
		return float64(v.Int), true
	case kindDouble:
		return v.Double, true
	}
	return 0, false
}

// compareStoredValues orders two values of the same comparable class.
// ok is false when the kinds cannot be ordered against each other.
func compareStoredValues(a, b storedValue) (int, bool) {
	an, aok := numericStored(a)
	bn, bok := numericStored(b)
	if aok && bok {
		switch {
		case an < bn:
			return -1, true
		case an > bn:
			return 1, true
		default:
			return 0, true
		}
	}
	if a.Kind != b.Kind {
		return 0, false
	}
	switch a.Kind {
	case kindStr:
		return strings.Compare(a.Str, b.Str), true
	case "ts":
		return a.Timestamp.Compare(b.Timestamp), true
	case kindBytes:
		return bytes.Compare([]byte(a.BytesB64), []byte(b.BytesB64)), true
	}
	return 0, false
}

func storedValuesEqual(a, b storedValue) bool {
	an, aok := numericStored(a)
	bn, bok := numericStored(b)
	if aok && bok {
		return an == bn
	}
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case kindNull:
		return true
	case kindBool:
		return a.Bool == b.Bool
	case kindStr:
		return a.Str == b.Str
	case "ts":
		return a.Timestamp.Equal(b.Timestamp)
	case kindBytes:
		return a.BytesB64 == b.BytesB64
	case kindMap:
		if len(a.Map) != len(b.Map) {
			return false
		}
		for k, av := range a.Map {
			bv, ok := b.Map[k]
			if !ok || !storedValuesEqual(av, bv) {
				return false
			}
		}
		return true
	case kindArray:
		if len(a.Array) != len(b.Array) {
			return false
		}
		for i, av := range a.Array {
			if !storedValuesEqual(av, b.Array[i]) {
				return false
			}
		}
		return true
	}
	return false
}

func listContains(list, v storedValue) bool {
	if list.Kind != kindArray {
		return false
	}
	for _, cand := range list.Array {
		if storedValuesEqual(v, cand) {
			return true
		}
	}
	return false
}

func arrayContains(v, needle storedValue) bool {
	if v.Kind != kindArray {
		return false
	}
	for _, cand := range v.Array {
		if storedValuesEqual(cand, needle) {
			return true
		}
	}
	return false
}

func arrayContainsAny(v, list storedValue) bool {
	if v.Kind != kindArray || list.Kind != kindArray {
		return false
	}
	for _, cand := range v.Array {
		for _, want := range list.Array {
			if storedValuesEqual(cand, want) {
				return true
			}
		}
	}
	return false
}
