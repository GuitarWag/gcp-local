package spanner

// restore.go: RestoreDatabase under google.spanner.database.v1. Builds the
// restored database from the source backup's snapshot, records it, and
// returns an already-complete LRO so clients never need to poll an
// Operations server.

import (
	"context"
	"fmt"

	adminpb "cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	longrunningpb "google.golang.org/genproto/googleapis/longrunning"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (a *adminServer) RestoreDatabase(ctx context.Context, req *adminpb.RestoreDatabaseRequest) (*longrunningpb.Operation, error) {
	parent, err := requireInstanceParent(req.GetParent())
	if err != nil {
		return nil, err
	}
	databaseID := req.GetDatabaseId()
	if len(databaseID) < backupIDMinLen || len(databaseID) > backupIDMaxLen || !backupIDRe.MatchString(databaseID) {
		return nil, errInvalidArgument("invalid database_id %q: must match [a-z][a-z0-9_-]*[a-z0-9], 2-60 chars", databaseID)
	}
	target := fmt.Sprintf("%s/databases/%s", parent, databaseID)

	source := req.GetBackup()
	src, ok := a.svc.backup(source)
	if !ok {
		return nil, errNotFound("Backup not found: %s", source)
	}
	if src.state != adminpb.Backup_READY {
		return nil, errFailedPrecondition("Backup is not READY: %s (state: %s)", source, src.state)
	}
	if a.svc.engine.hasDatabase(target) {
		return nil, errFailedPrecondition("Database already exists: %s", target)
	}
	if err := a.svc.engine.createDatabase(target); err != nil {
		return nil, err
	}
	if err := a.svc.engine.restoreSnapshot(target, src.snapshot); err != nil {
		_ = a.svc.engine.dropDatabase(target)
		return nil, err
	}

	createTime := nowUTC()
	restoreInfo := &adminpb.RestoreInfo{
		SourceType: adminpb.RestoreSourceType_BACKUP,
		SourceInfo: &adminpb.RestoreInfo_BackupInfo{
			BackupInfo: &adminpb.BackupInfo{Backup: source},
		},
	}
	rec := newDatabaseRecord(target, createTime, false)
	rec.restoreInfo = restoreInfo
	a.svc.recordDatabase(rec)

	response := &adminpb.Database{
		Name:                   target,
		State:                  adminpb.Database_READY,
		CreateTime:             timestamppb.New(createTime),
		VersionRetentionPeriod: "1h",
		RestoreInfo:            restoreInfo,
	}

	metadata := &adminpb.RestoreDatabaseMetadata{
		SourceType: adminpb.RestoreSourceType_BACKUP,
		SourceInfo: &adminpb.RestoreDatabaseMetadata_BackupInfo{
			BackupInfo: &adminpb.BackupInfo{Backup: source},
		},
	}

	op, err := a.svc.recordOperation(target, metadata, response, "")
	if err != nil {
		return nil, err
	}
	return op.toProto(), nil
}
