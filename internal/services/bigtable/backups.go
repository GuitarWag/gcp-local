package bigtable

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	btapb "cloud.google.com/go/bigtable/admin/apiv2/adminpb"
	"google.golang.org/genproto/googleapis/longrunning"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ---- backups (gRPC admin) ---------------------------------------------------

const (
	backupIDRegexp = `^[_a-zA-Z0-9][-_.a-zA-Z0-9]*$`
	// defaultPageSize mirrors the real API's max-allowed page size when
	// PageSize is 0 or negative.
	defaultPageSize  = 100
	hourMicros       = int64(time.Hour / time.Microsecond)
	dayMicros        = int64(24 * time.Hour / time.Microsecond)
	clusterParentErr = "parent must be of the form projects/<project>/instances/<instance>/clusters/<cluster>"
)

var (
	backupIDRE  = regexp.MustCompile(backupIDRegexp)
	filterField = regexp.MustCompile(`^\s*([a-z_][a-z0-9_]*)\s*(.*)$`)
)

func validBackupID(id string) bool {
	return len(id) >= 1 && len(id) <= 50 && backupIDRE.MatchString(id)
}

func validClusterParent(parent string) bool {
	i := strings.LastIndex(parent, "/clusters/")
	if i <= 0 {
		return false
	}
	rest := parent[i+len("/clusters/"):]
	if rest == "" || strings.Contains(rest, "/") {
		return false
	}
	parts := strings.Split(parent[:i], "/")
	return len(parts) == 4 && parts[0] == "projects" && parts[1] != "" && parts[2] == "instances" && parts[3] != ""
}

func validInstanceParent(parent string) bool {
	parts := strings.Split(parent, "/")
	return len(parts) == 4 && parts[0] == "projects" && parts[1] != "" && parts[2] == "instances" && parts[3] != ""
}

func microsOf(ts *timestamppb.Timestamp) int64 {
	if ts == nil {
		return 0
	}
	return ts.AsTime().UnixMicro()
}

func timestampAt(micros int64) *timestamppb.Timestamp {
	return timestamppb.New(time.UnixMicro(micros).UTC())
}

func validExpireTime(ts, now int64, maxDays int) error {
	if ts <= 0 {
		return errInvalidArgument("expire_time is required")
	}
	if ts < now+6*hourMicros {
		return errInvalidArgument("expire_time must be at least 6h in the future")
	}
	if ts > now+int64(maxDays)*dayMicros {
		return errInvalidArgument("expire_time must be at most %d days in the future", maxDays)
	}
	return nil
}

func backupStateProto(s string) btapb.Backup_State {
	if strings.EqualFold(s, "READY") {
		return btapb.Backup_READY
	}
	return btapb.Backup_STATE_UNSPECIFIED
}

func backupProto(rec *backupRecord) *btapb.Backup {
	out := &btapb.Backup{
		Name:         rec.Name,
		SourceTable:  rec.SourceTable,
		SourceBackup: rec.SourceBackup,
		ExpireTime:   timestampAt(rec.ExpireTime),
		StartTime:    timestampAt(rec.StartTime),
		EndTime:      timestampAt(rec.EndTime),
		SizeBytes:    rec.SizeBytes,
		State:        backupStateProto(rec.State),
		BackupType:   btapb.Backup_BackupType(rec.BackupType),
	}
	if rec.BackupType == int(btapb.Backup_HOT) && rec.HotToStandardTime > 0 {
		out.HotToStandardTime = timestampAt(rec.HotToStandardTime)
	}
	return out
}

func operationName(target, kind string, now int64) string {
	return fmt.Sprintf("%s/operations/%s_%d", target, kind, now)
}

// clusterSegment returns the cluster segment of a cluster parent, or "" when malformed.
func clusterSegment(parent string) string {
	i := strings.LastIndex(parent, "/clusters/")
	if i <= 0 {
		return ""
	}
	return parent[i+len("/clusters/"):]
}

// isNotFound reports whether err is a NOT_FOUND (i.e. the record is absent).
func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	st, ok := status.FromError(err)
	return ok && st.Code() == codes.NotFound
}

func backupIDErr(id string) error {
	return errInvalidArgument("invalid backup id %q: must be 1-50 chars of [_a-zA-Z0-9][-_.a-zA-Z0-9]*", id)
}

// CreateBackup creates the backup. No cluster resources exist in the
// emulator, so the backup is keyed by the cluster parent segment.
func (a *adminServer) CreateBackup(_ context.Context, req *btapb.CreateBackupRequest) (*longrunning.Operation, error) {
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	parent := req.GetParent()
	if !validClusterParent(parent) || clusterSegment(parent) == "-" {
		return nil, errInvalidArgument(clusterParentErr)
	}
	id := req.GetBackupId()
	if !validBackupID(id) {
		return nil, backupIDErr(id)
	}
	reqBackup := req.GetBackup()
	if reqBackup == nil {
		return nil, errInvalidArgument("backup is required")
	}
	sourceTable := reqBackup.GetSourceTable()
	if sourceTable == "" {
		return nil, errInvalidArgument("source_table is required")
	}
	if _, err := a.svc.loadTable(sourceTable); err != nil {
		return nil, err
	}
	now := microsNow()
	if err := validExpireTime(microsOf(reqBackup.GetExpireTime()), now, 90); err != nil {
		return nil, err
	}
	name := parent + "/backups/" + id
	if _, err := a.svc.loadBackup(name); err == nil {
		return nil, statusErrorf(codes.AlreadyExists, "backup %q already exists", name)
	}
	backupType := int(btapb.Backup_STANDARD)
	if t := reqBackup.GetBackupType(); t == btapb.Backup_STANDARD || t == btapb.Backup_HOT {
		backupType = int(t)
	}
	sizeInt, err := a.svc.rowSize(sourceTable)
	if err != nil {
		return nil, statusErrorf(codes.Internal, "backup size: %v", err)
	}
	sizeBytes := int64(sizeInt)
	rec := &backupRecord{
		Name:        name,
		SourceTable: sourceTable,
		ExpireTime:  microsOf(reqBackup.GetExpireTime()),
		StartTime:   now,
		EndTime:     now,
		SizeBytes:   sizeBytes,
		State:       "READY",
		BackupType:  backupType,
	}
	if backupType == int(btapb.Backup_HOT) {
		rec.HotToStandardTime = microsOf(reqBackup.GetHotToStandardTime())
	}
	if err := a.svc.saveBackup(rec); err != nil {
		return nil, statusErrorf(codes.Internal, "persist backup: %v", err)
	}
	metadata := &btapb.CreateBackupMetadata{
		Name:        name,
		SourceTable: sourceTable,
		StartTime:   timestampAt(rec.StartTime),
		EndTime:     timestampAt(rec.EndTime),
	}
	return a.backupLRO(name, "create", metadata, now)
}

func (a *adminServer) backupLRO(target, kind string, metadata proto.Message, now int64) (*longrunning.Operation, error) {
	any, err := anypb.New(metadata)
	if err != nil {
		return nil, statusErrorf(codes.Internal, "marshal metadata: %v", err)
	}
	return &longrunning.Operation{
		Name:     operationName(target, kind, now),
		Done:     true,
		Metadata: any,
	}, nil
}

// GetBackup returns one backup; missing is NOT_FOUND.
func (a *adminServer) GetBackup(_ context.Context, req *btapb.GetBackupRequest) (*btapb.Backup, error) {
	name := req.GetName()
	if name == "" {
		return nil, errInvalidArgument("backup name is required")
	}
	rec, err := a.svc.loadBackup(name)
	if err != nil {
		return nil, err
	}
	return backupProto(rec), nil
}

// ListBackups lists backups under the parent cluster segment (or all clusters
// of the instance when the cluster segment is "-"). Filter and OrderBy are
// applied best-effort; the page token is an opaque offset.
func (a *adminServer) ListBackups(_ context.Context, req *btapb.ListBackupsRequest) (*btapb.ListBackupsResponse, error) {
	parent := req.GetParent()
	if !validClusterParent(parent) {
		return nil, errInvalidArgument(clusterParentErr)
	}
	var prefix, wildcard string
	if strings.HasSuffix(parent, "/clusters/-") {
		wildcard = instanceParent(parent)
		if wildcard == "" {
			return nil, errInvalidArgument(clusterParentErr)
		}
		prefix = wildcard + "/clusters/"
	} else {
		prefix = parent + "/backups/"
	}
	res, err := a.svc.listBackups(prefix)
	if err != nil {
		return nil, err
	}
	filtered := make([]*backupRecord, 0, len(res))
	for _, rec := range res {
		if !strings.HasPrefix(rec.Name, prefix) {
			continue
		}
		ok, err := filterBackups(rec, req.GetFilter())
		if err != nil {
			return nil, err
		}
		if ok {
			filtered = append(filtered, rec)
		}
	}
	sortRecords(filtered, parseOrderBy(req.GetOrderBy()))
	page, nextToken, err := paginate(filtered, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := &btapb.ListBackupsResponse{Backups: make([]*btapb.Backup, 0, len(page))}
	for _, rec := range page {
		out.Backups = append(out.Backups, backupProto(rec))
	}
	out.NextPageToken = nextToken
	return out, nil
}

// UpdateBackup applies the masked fields; unsupported paths are INVALID_ARGUMENT.
func (a *adminServer) UpdateBackup(_ context.Context, req *btapb.UpdateBackupRequest) (*btapb.Backup, error) {
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	reqBackup := req.GetBackup()
	if reqBackup == nil {
		return nil, errInvalidArgument("backup is required")
	}
	name := reqBackup.GetName()
	if name == "" {
		return nil, errInvalidArgument("backup name is required")
	}
	rec, err := a.svc.loadBackup(name)
	if err != nil {
		return nil, err
	}
	now := microsNow()
	for _, path := range req.GetUpdateMask().GetPaths() {
		if err := applyBackupMaskField(rec, reqBackup, path, now); err != nil {
			return nil, err
		}
	}
	if err := a.svc.saveBackup(rec); err != nil {
		return nil, statusErrorf(codes.Internal, "persist backup: %v", err)
	}
	return backupProto(rec), nil
}

// applyBackupMaskField applies one masked field to rec.
func applyBackupMaskField(rec *backupRecord, reqBackup *btapb.Backup, path string, now int64) error {
	switch path {
	case fieldExpireTime:
		ts := microsOf(reqBackup.GetExpireTime())
		if ts <= 0 {
			return errInvalidArgument("expire_time is required")
		}
		if err := validExpireTime(ts, now, 90); err != nil {
			return err
		}
		rec.ExpireTime = ts
		return nil
	case "hot_to_standard_time":
		if rec.BackupType != int(btapb.Backup_HOT) {
			return statusErrorf(codes.FailedPrecondition, "hot_to_standard_time is only valid on a HOT backup")
		}
		ts := microsOf(reqBackup.GetHotToStandardTime())
		if ts <= 0 {
			return errInvalidArgument("hot_to_standard_time is required")
		}
		rec.HotToStandardTime = ts
		return nil
	}
	return errInvalidArgument("unsupported update path %q", path)
}

// DeleteBackup deletes a backup; missing is NOT_FOUND.
func (a *adminServer) DeleteBackup(_ context.Context, req *btapb.DeleteBackupRequest) (*emptypb.Empty, error) {
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	name := req.GetName()
	if name == "" {
		return nil, errInvalidArgument("backup name is required")
	}
	if err := a.svc.deleteBackup(name); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// CopyBackup copies a READY, non-copied backup into a destination cluster.
func (a *adminServer) CopyBackup(_ context.Context, req *btapb.CopyBackupRequest) (*longrunning.Operation, error) {
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	parent := req.GetParent()
	if !validClusterParent(parent) || clusterSegment(parent) == "-" {
		return nil, errInvalidArgument(clusterParentErr)
	}
	id := req.GetBackupId()
	if !validBackupID(id) {
		return nil, backupIDErr(id)
	}
	name := parent + "/backups/" + id
	if _, err := a.svc.loadBackup(name); err == nil {
		return nil, statusErrorf(codes.AlreadyExists, "backup %q already exists", name)
	}
	sourceName := req.GetSourceBackup()
	if sourceName == "" {
		return nil, errInvalidArgument("source_backup is required")
	}
	src, err := a.svc.loadBackup(sourceName)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(src.State, "READY") {
		return nil, statusErrorf(codes.FailedPrecondition, "source backup %q is not READY (state %q)", sourceName, src.State)
	}
	if src.SourceBackup != "" {
		return nil, statusErrorf(codes.FailedPrecondition, "copying a copied backup %q is not allowed", sourceName)
	}
	now := microsNow()
	if err := validExpireTime(microsOf(req.GetExpireTime()), now, 30); err != nil {
		return nil, err
	}
	rec := &backupRecord{
		Name:         name,
		SourceTable:  src.SourceTable,
		SourceBackup: src.Name,
		ExpireTime:   microsOf(req.GetExpireTime()),
		StartTime:    now,
		EndTime:      now,
		SizeBytes:    src.SizeBytes,
		State:        "READY",
		BackupType:   src.BackupType,
	}
	if src.BackupType == int(btapb.Backup_HOT) && src.HotToStandardTime > 0 {
		rec.HotToStandardTime = src.HotToStandardTime
	}
	if err := a.svc.saveBackup(rec); err != nil {
		return nil, statusErrorf(codes.Internal, "persist backup: %v", err)
	}
	metadata := &btapb.CopyBackupMetadata{
		Name: name,
		SourceBackupInfo: &btapb.BackupInfo{
			Backup:      src.Name,
			SourceTable: src.SourceTable,
			StartTime:   timestampAt(src.StartTime),
			EndTime:     timestampAt(src.EndTime),
		},
	}
	return a.backupLRO(name, "copy", metadata, now)
}

// RestoreTable restores a backup into a fresh table. The source table's
// column families and rows are copied when it still exists ("data preserved");
// the restored table inherits no other configuration.
func (a *adminServer) RestoreTable(_ context.Context, req *btapb.RestoreTableRequest) (*longrunning.Operation, error) {
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	parent := req.GetParent()
	if !validInstanceParent(parent) {
		return nil, errInvalidArgument("parent must be of the form projects/<project>/instances/<instance>")
	}
	tableID := req.GetTableId()
	if tableID == "" {
		return nil, errInvalidArgument("table_id is required")
	}
	sourceName := req.GetBackup()
	if sourceName == "" {
		return nil, errInvalidArgument("source backup is required")
	}
	src, err := a.svc.loadBackup(sourceName)
	if err != nil {
		return nil, err
	}
	targetName := parent + "/tables/" + tableID
	if _, err := a.svc.loadTable(targetName); err == nil {
		return nil, statusErrorf(codes.FailedPrecondition, "table %q already exists", targetName)
	} else if err != nil && !isNotFound(err) {
		return nil, err
	}
	target, err := a.buildRestoredTable(targetName, src)
	if err != nil {
		return nil, err
	}
	if err := a.svc.saveTable(target); err != nil {
		return nil, statusErrorf(codes.Internal, "persist table: %v", err)
	}
	metadata := &btapb.RestoreTableMetadata{
		Name:       targetName,
		SourceType: btapb.RestoreSourceType_BACKUP,
		SourceInfo: &btapb.RestoreTableMetadata_BackupInfo{
			BackupInfo: &btapb.BackupInfo{Backup: sourceName},
		},
	}
	return a.backupLRO(targetName, "restore", metadata, microsNow())
}

// buildRestoredTable builds the fresh restored table record.
func (a *adminServer) buildRestoredTable(targetName string, src *backupRecord) (*table, error) {
	t := &table{meta: tableMeta{
		Name:     targetName,
		Families: map[string]*familyMeta{},
		RestoreInfo: &btapb.RestoreInfo{
			SourceType: btapb.RestoreSourceType_BACKUP,
			SourceInfo: &btapb.RestoreInfo_BackupInfo{
				BackupInfo: &btapb.BackupInfo{Backup: src.Name},
			},
		},
	}}
	srcTable, err := a.svc.loadTable(src.SourceTable)
	if err != nil || srcTable == nil {
		return t, nil
	}
	srcMeta := srcTable.meta
	t.meta.Families = copyFamilies(srcMeta.Families, targetName)
	keys, err := a.svc.rowKeys(src.SourceTable)
	if err != nil {
		return nil, statusErrorf(codes.Internal, "restore row keys: %v", err)
	}
	for _, key := range keys {
		r, err := a.svc.loadRow(src.SourceTable, key)
		if err != nil {
			return nil, statusErrorf(codes.Internal, "restore row %q: %v", key, err)
		}
		if r == nil {
			continue
		}
		if err := a.svc.saveRow(targetName, r); err != nil {
			return nil, statusErrorf(codes.Internal, "restore row %q: %v", key, err)
		}
	}
	return t, nil
}

// copyFamilies deep-copies column-family metadata into the fresh target table.
func copyFamilies(in map[string]*familyMeta, targetTable string) map[string]*familyMeta {
	out := make(map[string]*familyMeta, len(in))
	for id, fm := range in {
		cp := &familyMeta{
			Name:  targetTable + "/columnFamilies/" + id,
			Order: fm.Order,
		}
		if fm.Gc != nil {
			cp.Gc = proto.Clone(fm.Gc).(*btapb.GcRule)
		}
		if fm.Value != nil {
			cp.Value = proto.Clone(fm.Value).(*btapb.Type)
		}
		out[id] = cp
	}
	return out
}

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
