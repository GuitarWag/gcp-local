package spanner

// schedules.go: BackupSchedule CRUD — CreateBackupSchedule /
// GetBackupSchedule / ListBackupSchedules / UpdateBackupSchedule /
// DeleteBackupSchedule. Schedules are records only: the emulator never
// fires them. State is in memory on the Service, same lifecycle as the
// engine.

import (
	"sort"
	"strings"
	"time"

	adminpb "cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// backupScheduleRecord is one stored backup schedule. The emulator stores
// the schedule spec as given and never runs it.
type backupScheduleRecord struct {
	name              string
	spec              *adminpb.BackupScheduleSpec
	fullBackup        bool
	retentionDuration *durationpb.Duration
	encryptionConfig  *adminpb.CreateBackupEncryptionConfig
	updateTime        time.Time
	seq               uint64 // insertion order, assigned by recordBackupSchedule
}

// recordBackupSchedule stores (or overwrites) a schedule record by name and
// stamps it with the insertion sequence used to order lists.
func (s *Service) recordBackupSchedule(rec *backupScheduleRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	rec.seq = s.seq
	s.schedules[rec.name] = rec
}

// backupSchedule returns a stored schedule record.
func (s *Service) backupSchedule(name string) (*backupScheduleRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.schedules[name]
	return rec, ok
}

// dropBackupScheduleRecord removes a schedule record. Absent records are
// ignored.
func (s *Service) dropBackupScheduleRecord(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.schedules, name)
}

// listBackupScheduleRecords returns the schedule records whose name is under
// the given database, sorted by name ascending.
func (s *Service) listBackupScheduleRecords(database string) []*backupScheduleRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	prefix := strings.TrimSuffix(database, "/") + "/backupSchedules/"
	out := make([]*backupScheduleRecord, 0)
	for _, rec := range s.schedules {
		if strings.HasPrefix(rec.name, prefix) {
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// scheduleProtoOf renders the record as the wire BackupSchedule.
func scheduleProtoOf(rec *backupScheduleRecord) *adminpb.BackupSchedule {
	out := &adminpb.BackupSchedule{
		Name:              rec.name,
		Spec:              rec.spec,
		RetentionDuration: rec.retentionDuration,
		EncryptionConfig:  rec.encryptionConfig,
		UpdateTime:        timestamppb.New(rec.updateTime),
	}
	if rec.fullBackup {
		out.BackupTypeSpec = &adminpb.BackupSchedule_FullBackupSpec{
			FullBackupSpec: &adminpb.FullBackupSpec{},
		}
	}
	return out
}
