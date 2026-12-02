package firestore

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	pb "cloud.google.com/go/firestore/apiv1/firestorepb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const (
	kindInt    = "int"
	kindDouble = "double"
	kindMap    = "map"
	kindNull   = "null"
	kindStr    = "str"
	kindBytes  = "bytes"
	kindBool   = "bool"
	kindArray  = "array"
)

func (s *Service) listCollectionDocs(parent, collID string, allDesc bool) ([]*storedDoc, error) {
	prefix := parent + "/"
	all, err := s.store.List(nsDocs, prefix)
	if err != nil {
		return nil, err
	}
	docs := []*storedDoc{}
	for k, v := range all {
		var d storedDoc
		if json.Unmarshal(v, &d) != nil {
			continue
		}
		if !matchesCollection(k, prefix, collID, allDesc) {
			continue
		}
		d.Name = k
		docs = append(docs, &d)
	}
	return docs, nil
}

func matchesCollection(name, prefix, collID string, allDesc bool) bool {
	suffix := strings.TrimPrefix(name, prefix)
	if allDesc {
		segs := strings.Split(suffix, "/")
		return len(segs) >= 2 && segs[len(segs)-2] == collID
	}
	return strings.HasPrefix(suffix, collID+"/") && !strings.Contains(suffix[len(collID)+1:], "/")
}

func sortDocsByName(docs []*storedDoc, desc bool) {
	slices.SortFunc(docs, func(a, b *storedDoc) int {
		c := comparePathNames(a.Name, b.Name)
		if desc {
			return -c
		}
		return c
	})
}

func applyCursorClause(docs []*storedDoc, clause *pb.Cursor, desc, isStart bool) ([]*storedDoc, error) {
	if clause == nil || len(clause.GetValues()) == 0 {
		return docs, nil
	}
	cursor, err := cursorPath(clause.GetValues()[0])
	if err != nil {
		return nil, err
	}
	return filterCursor(docs, cursor, clause.GetBefore(), desc, isStart), nil
}

func applyOffsetLimit(docs []*storedDoc, offset int32, limit *wrapperspb.Int32Value) []*storedDoc {
	if offset > 0 {
		if int(offset) >= len(docs) {
			docs = []*storedDoc{}
		} else {
			docs = docs[int(offset):]
		}
	}
	if limit != nil {
		if limit.GetValue() < 0 {
			return []*storedDoc{}
		}
		if int(limit.GetValue()) < len(docs) {
			docs = docs[:int(limit.GetValue())]
		}
	}
	return docs
}

func validateAggs(aggs []*pb.StructuredAggregationQuery_Aggregation) ([]string, error) {
	aliases := map[string]bool{}
	missingAlias := 0
	finalAliases := make([]string, len(aggs))
	for i, agg := range aggs {
		alias := agg.GetAlias()
		if alias == "" {
			missingAlias++
			alias = fmt.Sprintf("field_%d", missingAlias)
		}
		if len(alias) > maxFieldNameBytes || reservedFieldNameRe.MatchString(alias) {
			return nil, invalidArgument(fmt.Errorf("invalid alias %q: not a valid document field name", alias))
		}
		if aliases[alias] {
			return nil, invalidArgument(fmt.Errorf("duplicate alias %q", alias))
		}
		aliases[alias] = true
		finalAliases[i] = alias
		if err := validateAgg(agg); err != nil {
			return nil, invalidArgument(err)
		}
	}
	return finalAliases, nil
}

func validateAgg(agg *pb.StructuredAggregationQuery_Aggregation) error {
	switch {
	case agg.GetCount() != nil:
		if up := agg.GetCount().GetUpTo(); up != nil && up.GetValue() <= 0 {
			return fmt.Errorf("count up_to must be greater than zero")
		}
	case agg.GetSum() != nil:
		if agg.GetSum().GetField().GetFieldPath() == "" {
			return fmt.Errorf("sum requires a field")
		}
	case agg.GetAvg() != nil:
		if agg.GetAvg().GetField().GetFieldPath() == "" {
			return fmt.Errorf("avg requires a field")
		}
	default:
		return fmt.Errorf("aggregation must specify an operator")
	}
	return nil
}
