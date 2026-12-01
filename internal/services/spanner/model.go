package spanner

// model.go: in-memory records for the Spanner administration state. Records
// carry no lock of their own; access is through the accessors in spanner.go
// (databases/backups) and operations.go (operations), all under Service.mu.

import (
	"time"

	adminpb "cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
)

// databaseRecord is one stored Spanner database. Restore info is a small set
// of names only; restore execution is not part of this record.
type databaseRecord struct {
	name                 string
	createTime           time.Time
	enableDropProtection bool
	state                adminpb.Database_State
	restoreInfo          *adminpb.RestoreInfo
}

func newDatabaseRecord(name string, createTime time.Time, enableDropProtection bool) *databaseRecord {
	return &databaseRecord{
		name:                 name,
		createTime:           createTime,
		enableDropProtection: enableDropProtection,
		state:                adminpb.Database_READY,
	}
}

// backupRecord is one stored Spanner backup. snapshot holds the SQL dump
// produced by engine.snapshotDatabase; it is what restore reads back.
type backupRecord struct {
	name          string
	database      string
	state         adminpb.Backup_State
	createTime    time.Time
	expireTime    time.Time
	versionTime   time.Time
	sizeBytes     int64
	maxExpireTime *time.Time
	snapshot      string
	seq           uint64 // insertion order, assigned by recordBackup
}

func newBackupRecord(name, database string, createTime, expireTime, versionTime time.Time, sizeBytes int64, maxExpireTime *time.Time, snapshot string) *backupRecord {
	return &backupRecord{
		name:          name,
		database:      database,
		state:         adminpb.Backup_READY,
		createTime:    createTime,
		expireTime:    expireTime,
		versionTime:   versionTime,
		sizeBytes:     sizeBytes,
		maxExpireTime: maxExpireTime,
		snapshot:      snapshot,
	}
}

// backupScheduleRecord is one stored backup schedule.
type backupScheduleRecord struct {
	name              string
	spec              *adminpb.BackupScheduleSpec
	retentionDuration *durationpb.Duration
	encryptionConfig  *adminpb.CreateBackupEncryptionConfig
	updateTime        time.Time
}

func newBackupScheduleRecord(name string, spec *adminpb.BackupScheduleSpec, retentionDuration *durationpb.Duration, encryptionConfig *adminpb.CreateBackupEncryptionConfig, updateTime time.Time) *backupScheduleRecord {
	return &backupScheduleRecord{
		name:              name,
		spec:              spec,
		retentionDuration: retentionDuration,
		encryptionConfig:  encryptionConfig,
		updateTime:        updateTime,
	}
}

// operationRecord is one completed long-running operation. Records are never
// created with done=false: the emulator finishes every operation synchronously.
type operationRecord struct {
	name      string
	seq       uint64 // insertion order, assigned by recordOperation
	done      bool
	metadata  *anypb.Any // marshalled Any
	response  *anypb.Any // marshalled Any
	errorText string
}

func newOperationRecord(name string, seq uint64, done bool, metadata, response *anypb.Any, errorText string) *operationRecord {
	return &operationRecord{
		name:      name,
		seq:       seq,
		done:      done,
		metadata:  metadata,
		response:  response,
		errorText: errorText,
	}
}
