package bigtable

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	btapb "cloud.google.com/go/bigtable/admin/apiv2/adminpb"
	longrunningpb "cloud.google.com/go/longrunning/autogen/longrunningpb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ---- backups (gRPC admin) ----------------------------------------------------

const (
	backupIDRegexp   = `^[_a-zA-Z0-9][-_.a-zA-Z0-9]*$`
	hourMicros       = int64(time.Hour / time.Microsecond)
	dayMicros        = int64(24 * time.Hour / time.Microsecond)
	clusterParentErr = "parent must be of the form projects/<project>/instances/<instance>/clusters/<cluster>"
)

var backupIDRE = regexp.MustCompile(backupIDRegexp)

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

// backupTypeProto maps the stored backup type int to the proto enum, keeping
// only the values the record writer can produce.
func backupTypeProto(v int) btapb.Backup_BackupType {
	if v == int(btapb.Backup_HOT) {
		return btapb.Backup_HOT
	}
	return btapb.Backup_STANDARD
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
		BackupType:   backupTypeProto(rec.BackupType),
		// The real API reports Google-default encryption with no key version
		// or status; the Go SDK dereferences this field, so it must be set.
		EncryptionInfo: &btapb.EncryptionInfo{
			EncryptionType: btapb.EncryptionInfo_GOOGLE_DEFAULT_ENCRYPTION,
		},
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
func (a *adminServer) CreateBackup(_ context.Context, req *btapb.CreateBackupRequest) (*longrunningpb.Operation, error) {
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
	if backupType != int(btapb.Backup_HOT) && microsOf(reqBackup.GetHotToStandardTime()) != 0 {
		return nil, statusErrorf(codes.FailedPrecondition, "hot_to_standard_time is only valid on a HOT backup")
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
	return a.backupLRO(name, "create", backupProto(rec), metadata, now)
}

func (a *adminServer) backupLRO(target, kind string, result, metadata proto.Message, now int64) (*longrunningpb.Operation, error) {
	resultAny, err := anypb.New(result)
	if err != nil {
		return nil, statusErrorf(codes.Internal, "marshal result: %v", err)
	}
	metadataAny, err := anypb.New(metadata)
	if err != nil {
		return nil, statusErrorf(codes.Internal, "marshal metadata: %v", err)
	}
	return &longrunningpb.Operation{
		Name:     operationName(target, kind, now),
		Done:     true,
		Metadata: metadataAny,
		Result:   &longrunningpb.Operation_Response{Response: resultAny},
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
	sortRecords(filtered)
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
	for _, path := range req.GetUpdateMask().GetPaths() {
		if err := applyBackupMaskField(rec, reqBackup, path); err != nil {
			return nil, err
		}
	}
	if err := a.svc.saveBackup(rec); err != nil {
		return nil, statusErrorf(codes.Internal, "persist backup: %v", err)
	}
	return backupProto(rec), nil
}

// applyBackupMaskField applies one masked field to rec. Expire bounds
// anchor to StartTime (creation time), not the request time.
func applyBackupMaskField(rec *backupRecord, reqBackup *btapb.Backup, path string) error {
	switch path {
	case "expire_time":
		ts := microsOf(reqBackup.GetExpireTime())
		if ts <= 0 {
			return errInvalidArgument("expire_time is required")
		}
		if ts < rec.StartTime+6*hourMicros {
			return errInvalidArgument("expire_time must be at least 6h after the backup creation time")
		}
		if ts > rec.StartTime+90*dayMicros {
			return errInvalidArgument("expire_time must be at most 90 days after the backup creation time")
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
	a.svc.cleanupPolicy(name)
	return &emptypb.Empty{}, nil
}

// CopyBackup copies a READY, non-copied backup into a destination cluster.
func (a *adminServer) CopyBackup(_ context.Context, req *btapb.CopyBackupRequest) (*longrunningpb.Operation, error) {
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
	return a.backupLRO(name, "copy", backupProto(rec), metadata, now)
}
