package spanner

// backup.go: BackupAdmin surface — CreateBackup / GetBackup / ListBackups /
// UpdateBackup / DeleteBackup / CopyBackup. The admin server struct is shared
// with admin.go; every operation here runs synchronously and returns an
// already-complete operation.

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	longrunningpb "cloud.google.com/go/longrunning/autogen/longrunningpb"
	adminpb "cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	minBackupLifetime = 6 * time.Hour
	maxBackupLifetime = 366 * 24 * time.Hour
)

var (
	backupIDRe     = regexp.MustCompile(`^[a-z][a-z0-9_-]*[a-z0-9]$`)
	backupIDMinLen = 2
	backupIDMaxLen = 60
)

// requireInstanceParent validates and normalises the instance path
// projects/<project>/instances/<instance>.
func requireInstanceParent(parent string) (string, error) {
	p := strings.TrimSuffix(parent, "/")
	parts := strings.Split(p, "/")
	if len(parts) != 4 || parts[0] != "projects" || parts[2] != "instances" || parts[1] == "" || parts[3] == "" {
		return "", errInvalidArgument("invalid parent %q: expected projects/<project>/instances/<instance>", parent)
	}
	return p, nil
}

func validateBackupID(id string) error {
	if len(id) < backupIDMinLen || len(id) > backupIDMaxLen || !backupIDRe.MatchString(id) {
		return errInvalidArgument("invalid backup_id %q: must match [a-z][a-z0-9_-]*[a-z0-9], 2-60 chars", id)
	}
	return nil
}

func backupName(parent, backupID string) string {
	return parent + "/backups/" + backupID
}

// backupProtoOf renders the full output Backup for a stored record.
func backupProtoOf(rec *backupRecord) *adminpb.Backup {
	out := &adminpb.Backup{
		Name:            rec.name,
		Database:        rec.database,
		State:           rec.state,
		CreateTime:      timestamppb.New(rec.createTime),
		ExpireTime:      timestamppb.New(rec.expireTime),
		VersionTime:     timestamppb.New(rec.versionTime),
		SizeBytes:       rec.sizeBytes,
		EncryptionInfo:  &adminpb.EncryptionInfo{EncryptionType: adminpb.EncryptionInfo_GOOGLE_DEFAULT_ENCRYPTION},
		DatabaseDialect: adminpb.DatabaseDialect_GOOGLE_STANDARD_SQL,
	}
	if rec.maxExpireTime != nil {
		out.MaxExpireTime = timestamppb.New(*rec.maxExpireTime)
	}
	return out
}

func (a *adminServer) CreateBackup(ctx context.Context, req *adminpb.CreateBackupRequest) (*longrunningpb.Operation, error) {
	parent, err := requireInstanceParent(req.GetParent())
	if err != nil {
		return nil, err
	}
	backupID := req.GetBackupId()
	if err := validateBackupID(backupID); err != nil {
		return nil, err
	}

	backup := req.GetBackup()
	if backup == nil || strings.TrimSpace(backup.GetDatabase()) == "" {
		return nil, errInvalidArgument("backup.database is required")
	}
	dbPath := backup.GetDatabase()
	name := backupName(parent, backupID)

	if !strings.HasPrefix(dbPath, parent+"/databases/") {
		return nil, errNotFound("Database not found: %s", dbPath)
	}
	if !a.svc.engine.hasDatabase(dbPath) {
		return nil, errNotFound("Database not found: %s", dbPath)
	}
	if _, ok := a.svc.backup(name); ok {
		return nil, errAlreadyExists("Backup already exists: %s", name)
	}

	if cfg := req.GetEncryptionConfig(); cfg != nil && cfg.GetEncryptionType() != adminpb.CreateBackupEncryptionConfig_GOOGLE_DEFAULT_ENCRYPTION {
		return nil, errInvalidArgument("unsupported encryption_config: %s (only GOOGLE_DEFAULT_ENCRYPTION is supported)", cfg.GetEncryptionType())
	}

	expire := backup.GetExpireTime()
	if expire == nil {
		return nil, errInvalidArgument("expire_time is required")
	}
	now := nowUTC()
	expireTime := expire.AsTime()
	if expireTime.Before(now.Add(minBackupLifetime)) || expireTime.After(now.Add(maxBackupLifetime)) {
		return nil, errInvalidArgument("expire_time %s must be at least 6 hours and at most 366 days from now", expireTime.Format(time.RFC3339))
	}
	versionTime := now
	if vt := backup.GetVersionTime(); vt != nil {
		versionTime = vt.AsTime()
	}

	snapshot, err := a.svc.engine.snapshotDatabase(dbPath)
	if err != nil {
		return nil, err
	}
	maxExpire := now.Add(maxBackupLifetime)
	rec := newBackupRecord(name, dbPath, now, expireTime, versionTime, int64(len(snapshot)), &maxExpire, snapshot)
	a.svc.recordBackup(rec)
	resp := backupProtoOf(rec)
	op, err := a.svc.recordOperation(name, &adminpb.CreateBackupMetadata{}, resp, "")
	if err != nil {
		return nil, err
	}
	return op.toProto(), nil
}

func (a *adminServer) GetBackup(ctx context.Context, req *adminpb.GetBackupRequest) (*adminpb.Backup, error) {
	rec, ok := a.svc.backup(req.GetName())
	if !ok {
		return nil, errNotFound("Backup not found: %s", req.GetName())
	}
	return backupProtoOf(rec), nil
}

func (a *adminServer) ListBackups(ctx context.Context, req *adminpb.ListBackupsRequest) (*adminpb.ListBackupsResponse, error) {
	parent, err := requireInstanceParent(req.GetParent())
	if err != nil {
		return nil, err
	}
	pred, err := parseBackupFilter(req.GetFilter())
	if err != nil {
		return nil, err
	}
	rec := a.svc.listBackupRecords(parent)
	filtered := make([]*backupRecord, 0, len(rec))
	for _, r := range rec {
		if pred(r) {
			filtered = append(filtered, r)
		}
	}
	sort.Slice(filtered, func(i, j int) bool {
		if !filtered[i].createTime.Equal(filtered[j].createTime) {
			return filtered[i].createTime.After(filtered[j].createTime)
		}
		return filtered[i].seq > filtered[j].seq
	})

	pageSize := req.GetPageSize()
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	offset := 0
	if pageToken := req.GetPageToken(); pageToken != "" {
		n, err := strconv.Atoi(pageToken)
		if err != nil || n < 0 {
			return nil, errInvalidArgument("invalid pageToken: %q", pageToken)
		}
		offset = n
	}
	if offset > len(filtered) {
		return nil, errInvalidArgument("invalid pageToken: %q", req.GetPageToken())
	}
	end := offset + int(pageSize)
	if end > len(filtered) {
		end = len(filtered)
	}
	next := ""
	if end < len(filtered) {
		next = strconv.Itoa(end)
	}
	resp := &adminpb.ListBackupsResponse{Backups: make([]*adminpb.Backup, 0, end-offset)}
	for _, r := range filtered[offset:end] {
		resp.Backups = append(resp.Backups, backupProtoOf(r))
	}
	resp.NextPageToken = next
	return resp, nil
}

func (a *adminServer) UpdateBackup(ctx context.Context, req *adminpb.UpdateBackupRequest) (*adminpb.Backup, error) {
	backup := req.GetBackup()
	if backup == nil {
		return nil, errInvalidArgument("backup is required")
	}
	mask := req.GetUpdateMask()
	if mask == nil || len(mask.GetPaths()) == 0 {
		return nil, errInvalidArgument("update_mask is required")
	}
	for _, p := range mask.GetPaths() {
		p = strings.TrimPrefix(p, "/")
		if p != "expire_time" {
			return nil, errInvalidArgument("unsupported field %q in update_mask: only expire_time is updatable", p)
		}
	}
	rec, ok := a.svc.backup(backup.GetName())
	if !ok {
		return nil, errNotFound("Backup not found: %s", backup.GetName())
	}
	expire := backup.GetExpireTime()
	if expire == nil {
		return nil, errInvalidArgument("expire_time is required")
	}
	now := nowUTC()
	expireTime := expire.AsTime()
	if expireTime.Before(now.Add(minBackupLifetime)) || expireTime.After(now.Add(maxBackupLifetime)) {
		return nil, errInvalidArgument("expire_time %s must be at least 6 hours and at most 366 days from now", expireTime.Format(time.RFC3339))
	}
	rec.expireTime = expireTime
	a.svc.recordBackup(rec)
	return backupProtoOf(rec), nil
}

func (a *adminServer) DeleteBackup(ctx context.Context, req *adminpb.DeleteBackupRequest) (*emptypb.Empty, error) {
	name := req.GetName()
	if _, ok := a.svc.backup(name); !ok {
		return nil, errNotFound("Backup not found: %s", name)
	}
	a.svc.dropBackupRecord(name)
	return &emptypb.Empty{}, nil
}

func (a *adminServer) CopyBackup(ctx context.Context, req *adminpb.CopyBackupRequest) (*longrunningpb.Operation, error) {
	parent, err := requireInstanceParent(req.GetParent())
	if err != nil {
		return nil, err
	}
	backupID := req.GetBackupId()
	if err := validateBackupID(backupID); err != nil {
		return nil, err
	}

	sourceName := req.GetSourceBackup()
	src, ok := a.svc.backup(sourceName)
	if !ok {
		return nil, errNotFound("Backup not found: %s", sourceName)
	}
	if src.state != adminpb.Backup_READY {
		return nil, errFailedPrecondition("Backup is not READY: %s (state: %s)", sourceName, src.state)
	}

	if cfg := req.GetEncryptionConfig(); cfg != nil && cfg.GetEncryptionType() == adminpb.CopyBackupEncryptionConfig_CUSTOMER_MANAGED_ENCRYPTION {
		return nil, errInvalidArgument("unsupported encryption_config: %s (CUSTOMER_MANAGED_ENCRYPTION is not supported)", cfg.GetEncryptionType())
	}

	expire := req.GetExpireTime()
	if expire == nil {
		return nil, errInvalidArgument("expire_time is required")
	}
	expireTime := expire.AsTime()
	if expireTime.Before(src.createTime.Add(minBackupLifetime)) || expireTime.After(src.createTime.Add(maxBackupLifetime)) {
		return nil, errInvalidArgument("expire_time %s must be at least 6 hours and at most 366 days from the source backup's create time (%s)", expireTime.Format(time.RFC3339), src.createTime.Format(time.RFC3339))
	}

	destName := backupName(parent, backupID)
	if _, ok := a.svc.backup(destName); ok {
		return nil, errAlreadyExists("Backup already exists: %s", destName)
	}

	snapshot, err := a.svc.engine.snapshotDatabase(src.database)
	if err != nil {
		return nil, err
	}
	createTime := nowUTC()
	maxExpire := createTime.Add(maxBackupLifetime)
	rec := newBackupRecord(destName, src.database, createTime, expireTime, createTime, int64(len(snapshot)), &maxExpire, snapshot)
	a.svc.recordBackup(rec)
	op, err := a.svc.recordOperation(destName, &adminpb.CopyBackupMetadata{}, backupProtoOf(rec), "")
	if err != nil {
		return nil, err
	}
	return op.toProto(), nil
}

// parseBackupFilter compiles a filter into a predicate. The subset is AND of
// `name:<substr>` and `database:<substr>` (contains, case-insensitive) and
// `state:<ENUM>` (equality, case-insensitive).
func parseBackupFilter(filter string) (func(*backupRecord) bool, error) {
	expr := strings.TrimSpace(filter)
	if expr == "" {
		return func(*backupRecord) bool { return true }, nil
	}
	upper := " " + strings.ToUpper(expr) + " "
	if strings.Contains(upper, "()") || strings.Contains(upper, " OR ") || strings.Contains(upper, " NOT ") {
		return nil, errInvalidArgument("unsupported filter expression %q", expr)
	}
	preds := make([]func(*backupRecord) bool, 0)
	for _, raw := range andRe.Split(expr, -1) {
		term := strings.TrimSpace(raw)
		if term == "" {
			continue
		}
		colon := strings.Index(term, ":")
		if colon < 0 {
			return nil, errInvalidArgument("unsupported filter term %q", term)
		}
		field := strings.ToLower(strings.TrimSpace(term[:colon]))
		value := unquoteValue(strings.TrimSpace(term[colon+1:]))
		if value == "" {
			return nil, errInvalidArgument("empty value in filter term %q", term)
		}
		switch field {
		case "name":
			value := strings.ToLower(value)
			preds = append(preds, func(rec *backupRecord) bool {
				return strings.Contains(strings.ToLower(rec.name), value)
			})
		case "database":
			value := strings.ToLower(value)
			preds = append(preds, func(rec *backupRecord) bool {
				return strings.Contains(strings.ToLower(rec.database), value)
			})
		case "state":
			value := strings.ToUpper(value)
			preds = append(preds, func(rec *backupRecord) bool {
				return strings.ToUpper(rec.state.String()) == value
			})
		default:
			return nil, errInvalidArgument("unsupported filter term %q", term)
		}
	}
	return func(rec *backupRecord) bool {
		for _, pred := range preds {
			if !pred(rec) {
				return false
			}
		}
		return true
	}, nil
}
