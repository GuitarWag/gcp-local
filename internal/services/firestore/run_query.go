package firestore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	pb "cloud.google.com/go/firestore/apiv1/firestorepb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GuitarWag/gcp-local/internal/state"
)

const (
	maxFieldNameBytes = 1500
	maxAggregations   = 5
)

var reservedFieldNameRe = regexp.MustCompile(`^__.*__$`)

func invalidArgument(err error) error {
	return status.Error(codes.InvalidArgument, err.Error())
}

func parseQueryParent(parent string) (string, error) {
	if parent == "" {
		return "", fmt.Errorf("parent is required")
	}
	parent = strings.TrimSuffix(parent, "/")
	segs := strings.Split(parent, "/")
	if len(segs) < 5 || segs[0] != "projects" || segs[2] != "databases" || segs[4] != "documents" {
		return "", fmt.Errorf("malformed parent %q", parent)
	}
	if segs[1] == "" || segs[3] == "" {
		return "", fmt.Errorf("malformed parent %q: project and database id are required", parent)
	}
	for _, s := range segs[5:] {
		if s == "" {
			return "", fmt.Errorf("malformed parent %q", parent)
		}
	}
	return parent, nil
}

func (f *firestoreServer) resolveParentDoc(raw string) (string, bool, error) {
	parent, err := parseQueryParent(raw)
	if err != nil {
		return "", false, err
	}
	if len(strings.Split(parent, "/")) == 5 {
		return parent, true, nil
	}
	if _, err := f.svc.getDoc(parent); err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return parent, false, nil
		}
		return "", false, err
	}
	return parent, true, nil
}

func resolveOrdering(sq *pb.StructuredQuery) (desc, ok bool) {
	orders := sq.GetOrderBy()
	if len(orders) == 0 {
		return false, true
	}
	if len(orders) > 1 || orders[0].GetField().GetFieldPath() != "__name__" {
		return false, false
	}
	switch orders[0].GetDirection() {
	case pb.StructuredQuery_DESCENDING:
		return true, true
	case pb.StructuredQuery_ASCENDING, pb.StructuredQuery_DIRECTION_UNSPECIFIED:
		return false, true
	}
	return false, false
}

func comparePathNames(a, b string) int {
	pa := strings.Split(a, "/")
	pb2 := strings.Split(b, "/")
	for i := 0; i < len(pa) && i < len(pb2); i++ {
		if c := strings.Compare(pa[i], pb2[i]); c != 0 {
			return c
		}
	}
	return len(pa) - len(pb2)
}

func cursorPath(v *pb.Value) (string, error) {
	if v == nil {
		return "", fmt.Errorf("cursor value is required")
	}
	if _, ok := v.GetValueType().(*pb.Value_ReferenceValue); !ok {
		return "", fmt.Errorf("cursor value must be a document reference")
	}
	if p := v.GetReferenceValue(); p != "" {
		return p, nil
	}
	return "", fmt.Errorf("cursor reference value is empty")
}

func filterCursor(docs []*storedDoc, cursor string, before, desc, isStart bool) []*storedDoc {
	out := []*storedDoc{}
	for _, d := range docs {
		c := comparePathNames(d.Name, cursor)
		if desc {
			c = -c
		}
		if isStart {
			if (before && c >= 0) || (!before && c > 0) {
				out = append(out, d)
			}
		} else if (!before && c <= 0) || (before && c < 0) {
			out = append(out, d)
		}
	}
	return out
}

func (s *Service) evalStructuredQuery(parent string, sq *pb.StructuredQuery) ([]*storedDoc, error) {
	if sq == nil {
		return nil, fmt.Errorf("structured query is required")
	}
	from := sq.GetFrom()
	if len(from) != 1 {
		return nil, fmt.Errorf("structured query must contain exactly one from clause")
	}
	collID := from[0].GetCollectionId()
	if collID == "" {
		return nil, fmt.Errorf("collection id is required")
	}
	allDesc := from[0].GetAllDescendants()
	desc, ok := resolveOrdering(sq)
	if !ok {
		return nil, fmt.Errorf("only __name__ ordering is supported")
	}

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
		d.Name = k
		suffix := strings.TrimPrefix(k, prefix)
		if allDesc {
			segs := strings.Split(suffix, "/")
			if len(segs) < 2 || segs[len(segs)-2] != collID {
				continue
			}
		} else if !strings.HasPrefix(suffix, collID+"/") || strings.Contains(suffix[len(collID)+1:], "/") {
			continue
		}
		docs = append(docs, &d)
	}

	slices.SortFunc(docs, func(a, b *storedDoc) int {
		c := comparePathNames(a.Name, b.Name)
		if desc {
			return -c
		}
		return c
	})

	if start := sq.GetStartAt(); start != nil && len(start.GetValues()) > 0 {
		cursor, err := cursorPath(start.GetValues()[0])
		if err != nil {
			return nil, err
		}
		docs = filterCursor(docs, cursor, start.GetBefore(), desc, true)
	}
	if end := sq.GetEndAt(); end != nil && len(end.GetValues()) > 0 {
		cursor, err := cursorPath(end.GetValues()[0])
		if err != nil {
			return nil, err
		}
		docs = filterCursor(docs, cursor, end.GetBefore(), desc, false)
	}

	if off := sq.GetOffset(); off > 0 {
		if off >= int32(len(docs)) {
			docs = []*storedDoc{}
		} else {
			docs = docs[off:]
		}
	}
	if lim := sq.GetLimit(); lim != nil {
		if lim.GetValue() < 0 {
			docs = []*storedDoc{}
		} else if int(lim.GetValue()) < len(docs) {
			docs = docs[:lim.GetValue()]
		}
	}
	return docs, nil
}

func splitFieldPath(path string) ([]string, error) {
	if path == "" {
		return nil, fmt.Errorf("field path is required")
	}
	var segs []string
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(path); i++ {
		c := path[i]
		switch {
		case inQuote && c == '\\' && i+1 < len(path):
			cur.WriteByte(path[i+1])
			i++
		case inQuote && c == '`':
			inQuote = false
		case !inQuote && c == '`':
			inQuote = true
		case !inQuote && c == '.':
			segs = append(segs, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	if inQuote {
		return nil, fmt.Errorf("unterminated quoted field path segment")
	}
	segs = append(segs, cur.String())
	for _, s := range segs {
		if s == "" {
			return nil, fmt.Errorf("field path must not contain empty segments")
		}
	}
	return segs, nil
}

func valueAtFieldPath(d *storedDoc, path string) *storedValue {
	segs, err := splitFieldPath(path)
	if err != nil {
		return nil
	}
	raw, ok := d.Fields[segs[0]]
	if !ok {
		return nil
	}
	var cur storedValue
	if err := json.Unmarshal(raw, &cur); err != nil {
		return nil
	}
	for i := 1; i < len(segs); i++ {
		if cur.Kind != "map" {
			return nil
		}
		next, ok := cur.Map[segs[i]]
		if !ok {
			return nil
		}
		cur = next
	}
	return &cur
}

type numericValue struct {
	isInt bool
	int   int64
	dbl   float64
}

func numericValues(docs []*storedDoc, path string) []*numericValue {
	var vals []*numericValue
	for _, d := range docs {
		v := valueAtFieldPath(d, path)
		if v == nil {
			continue
		}
		switch v.Kind {
		case "int":
			vals = append(vals, &numericValue{isInt: true, int: v.Int})
		case "double":
			vals = append(vals, &numericValue{isInt: false, dbl: v.Double})
		}
	}
	return vals
}

func aggregateSum(values []*numericValue) *pb.Value {
	if len(values) == 0 {
		return &pb.Value{ValueType: &pb.Value_IntegerValue{IntegerValue: 0}}
	}
	allInt := true
	sum := new(big.Int)
	dblSum := 0.0
	for _, v := range values {
		if v.isInt {
			sum.Add(sum, new(big.Int).SetInt64(v.int))
		} else {
			allInt = false
			dblSum += v.dbl
		}
	}
	if allInt {
		if sum.IsInt64() {
			return &pb.Value{ValueType: &pb.Value_IntegerValue{IntegerValue: sum.Int64()}}
		}
		f, _ := new(big.Float).SetInt(sum).Float64()
		return &pb.Value{ValueType: &pb.Value_DoubleValue{DoubleValue: f}}
	}
	return &pb.Value{ValueType: &pb.Value_DoubleValue{DoubleValue: dblSum}}
}

func aggregateAvg(values []*numericValue) *pb.Value {
	if len(values) == 0 {
		return &pb.Value{ValueType: &pb.Value_NullValue{}}
	}
	dblSum := 0.0
	for _, v := range values {
		if v.isInt {
			dblSum += float64(v.int)
		} else {
			dblSum += v.dbl
		}
	}
	return &pb.Value{ValueType: &pb.Value_DoubleValue{DoubleValue: dblSum / float64(len(values))}}
}

func parsePageToken(token string) (int, error) {
	if token == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(token)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid page token %q", token)
	}
	return n, nil
}

func (f *firestoreServer) RunAggregationQuery(req *pb.RunAggregationQueryRequest, stream pb.Firestore_RunAggregationQueryServer) error {
	parent, exists, err := f.resolveParentDoc(req.GetParent())
	if err != nil {
		return invalidArgument(err)
	}
	hreq := req.GetStructuredAggregationQuery()
	if hreq == nil {
		return invalidArgument(fmt.Errorf("structured aggregation query is required"))
	}
	sq := hreq.GetStructuredQuery()
	if sq == nil {
		return invalidArgument(fmt.Errorf("structured query is required"))
	}
	aggs := hreq.GetAggregations()
	if len(aggs) < 1 || len(aggs) > maxAggregations {
		return invalidArgument(fmt.Errorf("must specify 1 to 5 aggregations"))
	}

	aliases := map[string]bool{}
	missingAlias := 0
	finalAliases := make([]string, len(aggs))
	for i, agg := range aggs {
		alias := agg.GetAlias()
		if alias == "" {
			missingAlias++
			alias = fmt.Sprintf("field_%d", missingAlias)
		}
		if alias == "" || len(alias) > maxFieldNameBytes || reservedFieldNameRe.MatchString(alias) {
			return invalidArgument(fmt.Errorf("invalid alias %q: not a valid document field name", alias))
		}
		if aliases[alias] {
			return invalidArgument(fmt.Errorf("duplicate alias %q", alias))
		}
		aliases[alias] = true
		finalAliases[i] = alias
		switch {
		case agg.GetCount() != nil:
			if up := agg.GetCount().GetUpTo(); up != nil && up.GetValue() <= 0 {
				return invalidArgument(fmt.Errorf("count up_to must be greater than zero"))
			}
		case agg.GetSum() != nil:
			if agg.GetSum().GetField().GetFieldPath() == "" {
				return invalidArgument(fmt.Errorf("sum requires a field"))
			}
		case agg.GetAvg() != nil:
			if agg.GetAvg().GetField().GetFieldPath() == "" {
				return invalidArgument(fmt.Errorf("avg requires a field"))
			}
		default:
			return invalidArgument(fmt.Errorf("aggregation must specify an operator"))
		}
	}

	if !exists {
		return f.sendAggregationResponse(stream, []*storedDoc{}, aggs, finalAliases)
	}

	docs, err := f.svc.evalStructuredQuery(parent, sq)
	if err != nil {
		return invalidArgument(err)
	}
	return f.sendAggregationResponse(stream, docs, aggs, finalAliases)
}

func (f *firestoreServer) sendAggregationResponse(
	stream pb.Firestore_RunAggregationQueryServer,
	docs []*storedDoc,
	aggs []*pb.StructuredAggregationQuery_Aggregation,
	finalAliases []string,
) error {
	result := map[string]*pb.Value{}
	for i, agg := range aggs {
		alias := finalAliases[i]
		switch {
		case agg.GetCount() != nil:
			n := int64(len(docs))
			if up := agg.GetCount().GetUpTo(); up != nil && up.GetValue() < n {
				n = up.GetValue()
			}
			result[alias] = &pb.Value{ValueType: &pb.Value_IntegerValue{IntegerValue: n}}
		case agg.GetSum() != nil:
			result[alias] = aggregateSum(numericValues(docs, agg.GetSum().GetField().GetFieldPath()))
		case agg.GetAvg() != nil:
			result[alias] = aggregateAvg(numericValues(docs, agg.GetAvg().GetField().GetFieldPath()))
		}
	}
	return stream.Send(&pb.RunAggregationQueryResponse{
		Result:   &pb.AggregationResult{AggregateFields: result},
		ReadTime: timestamppb.New(time.Now().UTC()),
	})
}

func (f *firestoreServer) PartitionQuery(_ context.Context, req *pb.PartitionQueryRequest) (*pb.PartitionQueryResponse, error) {
	parent, _, err := f.resolveParentDoc(req.GetParent())
	if err != nil {
		return nil, invalidArgument(err)
	}
	if len(strings.Split(parent, "/")) != 5 {
		return nil, invalidArgument(fmt.Errorf("parent must be a database root, not a document parent"))
	}
	if req.GetPartitionCount() <= 0 {
		return nil, invalidArgument(fmt.Errorf("partition_count must be greater than zero"))
	}
	sq := req.GetStructuredQuery()
	if sq == nil {
		return nil, invalidArgument(fmt.Errorf("structured query is required"))
	}
	from := sq.GetFrom()
	if len(from) != 1 || from[0].GetCollectionId() == "" || !from[0].GetAllDescendants() {
		return nil, invalidArgument(fmt.Errorf("structured query must be a collection with all_descendants"))
	}
	orders := sq.GetOrderBy()
	if len(orders) != 1 || orders[0].GetField().GetFieldPath() != "__name__" ||
		(orders[0].GetDirection() != pb.StructuredQuery_ASCENDING && orders[0].GetDirection() != pb.StructuredQuery_DIRECTION_UNSPECIFIED) {
		return nil, invalidArgument(fmt.Errorf("structured query must be ordered by __name__ ascending"))
	}
	if sq.GetWhere() != nil || sq.GetSelect() != nil || sq.GetFindNearest() != nil ||
		sq.GetStartAt() != nil || sq.GetEndAt() != nil || sq.GetLimit() != nil || sq.GetOffset() > 0 {
		return nil, invalidArgument(fmt.Errorf("unsupported structured query clause"))
	}
	docs, err := f.svc.evalStructuredQuery(parent, sq)
	if err != nil {
		return nil, invalidArgument(err)
	}
	points := splitPoints(docs, req.GetPartitionCount())
	offset, err := parsePageToken(req.GetPageToken())
	if err != nil {
		return nil, invalidArgument(err)
	}
	if offset >= len(points) {
		return &pb.PartitionQueryResponse{}, nil
	}
	pageSize := int(req.GetPageSize())
	page := points[offset:]
	nextToken := ""
	if pageSize > 0 && pageSize < len(page) {
		page = page[:pageSize]
		nextToken = strconv.Itoa(offset + pageSize)
	}
	resp := &pb.PartitionQueryResponse{}
	for _, d := range page {
		resp.Partitions = append(resp.Partitions, &pb.Cursor{
			Values: []*pb.Value{{ValueType: &pb.Value_ReferenceValue{ReferenceValue: d.Name}}},
			Before: false,
		})
	}
	if nextToken != "" {
		resp.NextPageToken = nextToken
	}
	return resp, nil
}
