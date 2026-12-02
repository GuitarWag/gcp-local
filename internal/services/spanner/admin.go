package spanner

// admin.go: google.spanner.database.v1 DatabaseAdmin surface. Only what
// client libraries need to provision databases is implemented:
// CreateDatabase / UpdateDatabase / UpdateDatabaseDdl / DropDatabase /
// GetDatabase / GetDatabaseDdl / ListDatabases / ListDatabaseRoles /
// ListDatabaseOperations / ListBackupOperations. The LRO-returning calls
// respond with already-complete operations so clients never need an
// Operations server to poll.

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	adminpb "cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	longrunningpb "google.golang.org/genproto/googleapis/longrunning"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// pathProjects / pathInstances are the literal segments of GCP resource paths
// like projects/<project>/instances/<instance>/databases/<db>.
const (
	pathProjects  = "projects"
	pathInstances = "instances"
)

// adminServer implements adminpb.DatabaseAdminServer.
type adminServer struct {
	adminpb.UnimplementedDatabaseAdminServer
	svc *Service
}

func (a *adminServer) CreateDatabase(_ context.Context, req *adminpb.CreateDatabaseRequest) (*longrunningpb.Operation, error) {
	create := strings.TrimSpace(req.GetCreateStatement())
	if !hasPrefixFold(create, "CREATE DATABASE") {
		return nil, errInvalidArgument("CreateDatabase requires a CREATE DATABASE statement, got: %s", firstLine(create))
	}
	name := unquoteIdent(strings.TrimSpace(create[len("CREATE DATABASE"):]))
	if name == "" {
		return nil, errInvalidArgument("missing database name in CREATE DATABASE")
	}
	dbPath := fmt.Sprintf("%s/databases/%s", req.GetParent(), name)
	if err := a.svc.engine.createDatabase(dbPath); err != nil {
		return nil, err
	}
	// Apply extra statements (CREATE TABLE etc.) through the data path.
	for _, stmt := range req.GetExtraStatements() {
		if err := a.svc.execAdminDDL(dbPath, stmt); err != nil {
			_ = a.svc.engine.dropDatabase(dbPath)
			return nil, err
		}
	}
	rec := newDatabaseRecord(dbPath, nowUTC(), false)
	a.svc.recordDatabase(rec)
	db := rec.toProto()
	op, err := a.svc.recordOperation(dbPath, &adminpb.CreateDatabaseMetadata{}, db)
	if err != nil {
		return nil, err
	}
	return op.toProto(), nil
}

func (a *adminServer) UpdateDatabase(_ context.Context, req *adminpb.UpdateDatabaseRequest) (*longrunningpb.Operation, error) {
	dbName := req.GetDatabase().GetName()
	rec, ok := a.svc.database(dbName)
	if !ok {
		return nil, errNotFound("Database not found: %s", dbName)
	}
	paths := req.GetUpdateMask().GetPaths()
	if len(paths) == 0 {
		return nil, errInvalidArgument("update_mask is required: at least one path is required")
	}
	for _, p := range paths {
		if p != "enable_drop_protection" {
			return nil, errInvalidArgument("unsupported update mask path %q: only enable_drop_protection is updatable", p)
		}
	}
	rec.enableDropProtection = req.GetDatabase().GetEnableDropProtection()
	a.svc.recordDatabase(rec)
	db := rec.toProto()
	op, err := a.svc.recordOperation(dbName, &adminpb.UpdateDatabaseMetadata{}, db)
	if err != nil {
		return nil, err
	}
	return op.toProto(), nil
}

func (a *adminServer) UpdateDatabaseDdl(_ context.Context, req *adminpb.UpdateDatabaseDdlRequest) (*longrunningpb.Operation, error) {
	dbPath := req.GetDatabase()
	if !a.svc.engine.hasDatabase(dbPath) {
		return nil, errNotFound("Database not found: %s", dbPath)
	}
	for _, stmt := range req.GetStatements() {
		if err := a.svc.execAdminDDL(dbPath, stmt); err != nil {
			return nil, err
		}
	}
	op, err := a.svc.recordOperation(dbPath, &emptypb.Empty{}, &emptypb.Empty{})
	if err != nil {
		return nil, err
	}
	return op.toProto(), nil
}

func (a *adminServer) GetDatabase(_ context.Context, req *adminpb.GetDatabaseRequest) (*adminpb.Database, error) {
	rec, ok := a.svc.database(req.GetName())
	if !ok {
		return nil, errNotFound("Database not found: %s", req.GetName())
	}
	return rec.toProto(), nil
}

func (a *adminServer) GetDatabaseDdl(_ context.Context, req *adminpb.GetDatabaseDdlRequest) (*adminpb.GetDatabaseDdlResponse, error) {
	if !a.svc.engine.hasDatabase(req.GetDatabase()) {
		return nil, errNotFound("Database not found: %s", req.GetDatabase())
	}
	return &adminpb.GetDatabaseDdlResponse{Statements: a.svc.engine.ddlLog(req.GetDatabase())}, nil
}

func (a *adminServer) DropDatabase(_ context.Context, req *adminpb.DropDatabaseRequest) (*emptypb.Empty, error) {
	if err := a.svc.engine.dropDatabase(req.GetDatabase()); err != nil {
		return nil, err
	}
	a.svc.dropDatabaseRecord(req.GetDatabase())
	a.svc.cleanupPolicy(req.GetDatabase())
	a.svc.dropSchedulesForDatabase(req.GetDatabase())
	return &emptypb.Empty{}, nil
}

func (a *adminServer) ListDatabases(_ context.Context, req *adminpb.ListDatabasesRequest) (*adminpb.ListDatabasesResponse, error) {
	parent := strings.TrimSuffix(strings.TrimSpace(req.GetParent()), "/")
	if !isInstanceParent(parent) {
		return nil, errInvalidArgument("parent must be projects/<project>/instances/<instance>, got: %s", parent)
	}
	recs := a.svc.listDatabaseRecords(parent)
	page, next, err := paginateRecords(recs, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*adminpb.Database, 0, len(page))
	for _, rec := range page {
		out = append(out, rec.toProto())
	}
	return &adminpb.ListDatabasesResponse{Databases: out, NextPageToken: next}, nil
}

func (a *adminServer) ListDatabaseRoles(_ context.Context, req *adminpb.ListDatabaseRolesRequest) (*adminpb.ListDatabaseRolesResponse, error) {
	parent := strings.TrimSuffix(strings.TrimSpace(req.GetParent()), "/")
	if !isDatabaseParent(parent) {
		return nil, errInvalidArgument("parent must be projects/<project>/instances/<instance>/databases/<database>, got: %s", parent)
	}
	if _, ok := a.svc.database(parent); !ok {
		return nil, errNotFound("Database not found: %s", parent)
	}
	// No CREATE ROLE support: the role set is always empty. Keep the exact
	// wire shape — pagination, role-shaped names — over that empty set.
	page, next, err := paginateRecords([]*adminpb.DatabaseRole{}, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*adminpb.DatabaseRole, 0, len(page))
	out = append(out, page...)
	return &adminpb.ListDatabaseRolesResponse{DatabaseRoles: out, NextPageToken: next}, nil
}

func (a *adminServer) ListDatabaseOperations(ctx context.Context, req *adminpb.ListDatabaseOperationsRequest) (*adminpb.ListDatabaseOperationsResponse, error) {
	return a.svc.ListDatabaseOperations(req.GetParent(), req.GetFilter(), req.GetPageSize(), req.GetPageToken())
}

func (a *adminServer) ListBackupOperations(ctx context.Context, req *adminpb.ListBackupOperationsRequest) (*adminpb.ListBackupOperationsResponse, error) {
	return a.svc.ListBackupOperations(req.GetParent(), req.GetFilter(), req.GetPageSize(), req.GetPageToken())
}

// isInstanceParent reports whether s is projects/<project>/instances/<instance>.
func isInstanceParent(s string) bool {
	parts := strings.Split(s, "/")
	if len(parts) != 4 || parts[0] != pathProjects || parts[2] != pathInstances {
		return false
	}
	return strings.TrimSpace(parts[1]) != "" && strings.TrimSpace(parts[3]) != ""
}

// isDatabaseParent reports whether s is projects/<project>/instances/<instance>/databases/<database>.
func isDatabaseParent(s string) bool {
	parts := strings.Split(s, "/")
	if len(parts) != 6 || parts[0] != pathProjects || parts[2] != pathInstances || parts[4] != "databases" {
		return false
	}
	return strings.TrimSpace(parts[1]) != "" && strings.TrimSpace(parts[3]) != "" && strings.TrimSpace(parts[5]) != ""
}

// listDatabaseRecords returns the records whose name is under
// <parent>/databases/, sorted by name ascending.
func (s *Service) listDatabaseRecords(parent string) []*databaseRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	prefix := strings.TrimSuffix(parent, "/") + "/databases/"
	out := make([]*databaseRecord, 0)
	for _, rec := range s.databases {
		if strings.HasPrefix(rec.name, prefix) {
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// paginateRecords slices a full list into one page with the same opaque
// pageToken pattern as the operations registry: the token is the string
// offset of the next page. An offset beyond the list is an invalid token.
func paginateRecords[T any](items []T, pageSize int32, pageToken string) ([]T, string, error) {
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
	if offset > len(items) {
		return nil, "", errInvalidArgument("invalid pageToken: %q", pageToken)
	}
	end := offset + int(pageSize)
	if end > len(items) {
		end = len(items)
	}
	page := items[offset:end]
	next := ""
	if end < len(items) {
		next = strconv.Itoa(end)
	}
	return page, next, nil
}

// toProto renders the record as the wire Database, pinning create_time.
func (r *databaseRecord) toProto() *adminpb.Database {
	return &adminpb.Database{
		Name:                   r.name,
		State:                  adminpb.Database_READY,
		CreateTime:             timestamppb.New(r.createTime),
		VersionRetentionPeriod: "1h",
		EnableDropProtection:   r.enableDropProtection,
		RestoreInfo:            r.restoreInfo,
	}
}

// execAdminDDL runs one DDL statement through the same parser/executor the
// data path uses (via a synthetic session record).
func (s *Service) execAdminDDL(database, stmt string) error {
	sess := &sessionRecord{database: database}
	rs, err := s.runSQLArgs(sess, stmt, nil, nil)
	if err != nil {
		return err
	}
	_ = rs
	s.engine.recordDDL(database, stmt)
	return nil
}

func nowUTC() time.Time { return time.Now().UTC() }
