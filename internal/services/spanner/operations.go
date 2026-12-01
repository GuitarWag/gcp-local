package spanner

// operations.go: the long-running operation registry and the two operation
// list handlers. Every recorded operation is marked done immediately; there
// are no in-progress operations.

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	longrunningpb "cloud.google.com/go/longrunning/autogen/longrunningpb"
	adminpb "cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	rpcstatus "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
)

const defaultPageSize = 100

var (
	// andRe splits a filter into AND-connected terms; bigtable-style.
	andRe = regexp.MustCompile(`(?i)\s*AND\s*`)
	// doneRe matches the `done:<bool>` term only.
	doneRe = regexp.MustCompile(`(?i)^done\s*:\s*(.+)$`)
	// metadataTypeRe matches the `metadata.@type=<string>` term only.
	metadataTypeRe = regexp.MustCompile(`(?i)^metadata\.@type\s*=\s*(.+)$`)
)

// marshalAny converts a proto message (or an already-marshalled *anypb.Any)
// into the stored Any form.
func marshalAny(v any) (*anypb.Any, error) {
	if v == nil {
		return nil, nil
	}
	if a, ok := v.(*anypb.Any); ok {
		return a, nil
	}
	m, ok := v.(proto.Message)
	if !ok {
		return nil, errInvalidArgument("operation metadata/response must be a proto message or *anypb.Any, got %T", v)
	}
	a, err := anypb.New(m)
	if err != nil {
		return nil, errInternal("marshal operation value: %v", err)
	}
	return a, nil
}

// recordOperation stores one completed operation under <resource>/operations/<id>.
// metadata and response are marshalled eagerly so the registry can return
// them as-is for list operations. No running operations exist in this emulator.
func (s *Service) recordOperation(resource string, metadata, response any, errorText string) (*operationRecord, error) {
	if strings.TrimSpace(resource) == "" {
		return nil, errInvalidArgument("operation resource is required")
	}
	metadataAny, err := marshalAny(metadata)
	if err != nil {
		return nil, err
	}
	responseAny, err := marshalAny(response)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	opName := fmt.Sprintf("%s/operations/op-%d", resource, s.seq)
	rec := newOperationRecord(opName, s.seq, true, metadataAny, responseAny, errorText)
	s.operations[opName] = rec
	return rec, nil
}

// listDatabaseOperations returns the operations named under
// <parent>/databases/*/operations/<id>, in insertion order. The parent is
// the instance path (projects/<p>/instances/<i>).
func (s *Service) listDatabaseOperations(parent string) []*operationRecord {
	return s.listOperationsWithPrefix(strings.TrimSuffix(parent, "/") + "/databases/")
}

// listBackupOperations returns the operations named under
// <parent>/backups/*/operations/<id>, in insertion order.
func (s *Service) listBackupOperations(parent string) []*operationRecord {
	return s.listOperationsWithPrefix(strings.TrimSuffix(parent, "/") + "/backups/")
}

func (s *Service) listOperationsWithPrefix(prefix string) []*operationRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*operationRecord, 0)
	for _, rec := range s.operations {
		if strings.HasPrefix(rec.name, prefix) {
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].seq < out[j].seq })
	return out
}

// ListDatabaseOperations serves the DatabaseAdmin ListDatabaseOperations RPC.
func (s *Service) ListDatabaseOperations(parent, filter string, pageSize int32, pageToken string) (*adminpb.ListDatabaseOperationsResponse, error) {
	if strings.TrimSpace(parent) == "" {
		return nil, errInvalidArgument("parent is required")
	}
	page, next, err := s.paginateOperations(s.listDatabaseOperations(parent), filter, pageSize, pageToken)
	if err != nil {
		return nil, err
	}
	ops := make([]*longrunningpb.Operation, 0, len(page))
	for _, rec := range page {
		ops = append(ops, rec.toProto())
	}
	return &adminpb.ListDatabaseOperationsResponse{Operations: ops, NextPageToken: next}, nil
}

// ListBackupOperations serves the DatabaseAdmin ListBackupOperations RPC.
func (s *Service) ListBackupOperations(parent, filter string, pageSize int32, pageToken string) (*adminpb.ListBackupOperationsResponse, error) {
	if strings.TrimSpace(parent) == "" {
		return nil, errInvalidArgument("parent is required")
	}
	page, next, err := s.paginateOperations(s.listBackupOperations(parent), filter, pageSize, pageToken)
	if err != nil {
		return nil, err
	}
	ops := make([]*longrunningpb.Operation, 0, len(page))
	for _, rec := range page {
		ops = append(ops, rec.toProto())
	}
	return &adminpb.ListBackupOperationsResponse{Operations: ops, NextPageToken: next}, nil
}

func (s *Service) paginateOperations(recs []*operationRecord, filter string, pageSize int32, pageToken string) ([]*operationRecord, string, error) {
	pred, err := parseOperationFilter(filter)
	if err != nil {
		return nil, "", err
	}
	filtered := make([]*operationRecord, 0, len(recs))
	for _, rec := range recs {
		if pred(rec) {
			filtered = append(filtered, rec)
		}
	}
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	offset := 0
	if pageToken != "" {
		n, err := strconv.Atoi(pageToken)
		if err != nil || n < 0 {
			return nil, "", errInvalidArgument("invalid pageToken: %q", pageToken)
		}
		offset = n
	}
	if offset > len(filtered) {
		return nil, "", errInvalidArgument("invalid pageToken: %q", pageToken)
	}
	end := offset + int(pageSize)
	if end > len(filtered) {
		end = len(filtered)
	}
	page := filtered[offset:end]
	next := ""
	if end < len(filtered) {
		next = strconv.Itoa(end)
	}
	return page, next, nil
}

func (r *operationRecord) toProto() *longrunningpb.Operation {
	op := &longrunningpb.Operation{
		Name:     r.name,
		Metadata: r.metadata,
		Done:     r.done,
	}
	if r.errorText != "" {
		op.Result = &longrunningpb.Operation_Error{
			Error: &rpcstatus.Status{Code: int32(codes.Internal), Message: r.errorText},
		}
	} else if r.response != nil {
		op.Result = &longrunningpb.Operation_Response{Response: r.response}
	}
	return op
}

// parseOperationFilter compiles a filter string into a predicate. The subset
// is AND of `done:<bool>` and `metadata.@type=<string>` terms; every other
// expression is INVALID_ARGUMENT (3).
func parseOperationFilter(filter string) (func(*operationRecord) bool, error) {
	expr := strings.TrimSpace(filter)
	if expr == "" {
		return func(*operationRecord) bool { return true }, nil
	}
	upper := " " + strings.ToUpper(expr) + " "
	if strings.Contains(upper, "()") || strings.Contains(upper, " OR ") || strings.Contains(upper, " NOT ") {
		return nil, errInvalidArgument("unsupported filter expression %q", expr)
	}
	preds := make([]func(*operationRecord) bool, 0)
	for _, raw := range andRe.Split(expr, -1) {
		term := strings.TrimSpace(raw)
		if term == "" {
			continue
		}
		pred, err := matchOperationTerm(term)
		if err != nil {
			return nil, err
		}
		preds = append(preds, pred)
	}
	return func(rec *operationRecord) bool {
		for _, pred := range preds {
			if !pred(rec) {
				return false
			}
		}
		return true
	}, nil
}

func matchOperationTerm(term string) (func(*operationRecord) bool, error) {
	if m := doneRe.FindStringSubmatch(term); m != nil {
		b, err := parseBoolValue(strings.TrimSpace(m[1]))
		if err != nil {
			return nil, errInvalidArgument("invalid filter term %q: done must be true or false", term)
		}
		return func(rec *operationRecord) bool { return rec.done == b }, nil
	}
	if m := metadataTypeRe.FindStringSubmatch(term); m != nil {
		value := unquoteValue(strings.TrimSpace(m[1]))
		if value == "" {
			return nil, errInvalidArgument("empty value in filter term %q", term)
		}
		return func(rec *operationRecord) bool {
			return rec.metadata != nil && strings.EqualFold(rec.metadata.GetTypeUrl(), value)
		}, nil
	}
	return nil, errInvalidArgument("unsupported filter term %q", term)
}

func parseBoolValue(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, errInvalidArgument("invalid boolean value %q", s)
}

func unquoteValue(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}
