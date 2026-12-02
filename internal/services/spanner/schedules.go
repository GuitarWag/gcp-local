package spanner

// schedules.go: BackupSchedule CRUD — CreateBackupSchedule /
// GetBackupSchedule / ListBackupSchedules / UpdateBackupSchedule /
// DeleteBackupSchedule. Schedules are records only: the emulator never
// fires them. State is in memory on the Service, same lifecycle as the
// engine.

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	adminpb "cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/emptypb"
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
}

// recordBackupSchedule stores (or overwrites) a schedule record by name.
func (s *Service) recordBackupSchedule(rec *backupScheduleRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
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

// dropSchedulesForDatabase deletes every schedule record whose name is under
// the given database. Called when the database is dropped.
func (s *Service) dropSchedulesForDatabase(database string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prefix := strings.TrimSuffix(database, "/") + "/backupSchedules/"
	for name := range s.schedules {
		if strings.HasPrefix(name, prefix) {
			delete(s.schedules, name)
		}
	}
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

// scheduleIDRe matches the backup schedule id segment of a schedule name.
// The id is also length-checked; the regexp alone allows arbitrary lengths.
var scheduleIDRe = regexp.MustCompile(`^[a-z][a-z0-9_-]*[a-z0-9]$`)

// validateScheduleID checks the id segment against the real API's pattern.
func validateScheduleID(id string) error {
	if len(id) < 2 || len(id) > 60 || !scheduleIDRe.MatchString(id) {
		return errInvalidArgument("invalid backup_schedule_id %q: must match [a-z][a-z0-9_-]*[a-z0-9], 2-60 chars", id)
	}
	return nil
}

// requireDatabaseName validates the projects/.../databases/<database> path
// and returns its normalized form. Names are stored and looked up under
// this exact path, so all four RPCs must normalize the same way.
func requireDatabaseName(name string) (string, error) {
	normalized := strings.TrimSuffix(name, "/")
	parts := strings.Split(normalized, "/")
	if len(parts) != 6 ||
		parts[0] != "projects" || parts[2] != "instances" || parts[4] != "databases" ||
		parts[1] == "" || parts[3] == "" || parts[5] == "" {
		return "", errInvalidArgument("invalid database name %q: expected projects/<project>/instances/<instance>/databases/<database>", name)
	}
	return normalized, nil
}

// parseScheduleName validates <db>/backupSchedules/<id>: the db part
// through requireDatabaseName and the id through validateScheduleID.
func parseScheduleName(name string) error {
	parts := strings.Split(name, "/backupSchedules/")
	if len(parts) != 2 {
		return errInvalidArgument("invalid backup_schedule name %q: expected projects/<project>/instances/<instance>/databases/<database>/backupSchedules/<backup_schedule_id>", name)
	}
	if _, err := requireDatabaseName(parts[0]); err != nil {
		return err
	}
	return validateScheduleID(parts[1])
}

// paginateItems returns the page [offset, offset+pageSize) and the token for
// the next page (strconv.Itoa of the next offset). pageSize <= 0 means 100.
func paginateItems[T any](items []T, pageSize int32, pageToken string) ([]T, string, error) {
	if pageSize <= 0 {
		pageSize = 100
	}
	offset := 0
	if pageToken != "" {
		n, err := strconv.Atoi(pageToken)
		if err != nil || n < 0 || n > len(items) {
			return nil, "", errInvalidArgument("invalid pageToken: %q", pageToken)
		}
		offset = n
	}
	end := offset + int(pageSize)
	if end >= len(items) {
		return items[offset:], "", nil
	}
	return items[offset:end], strconv.Itoa(end), nil
}

const minScheduleRetention = 6 * time.Hour
const maxScheduleRetention = 366 * 24 * time.Hour

func scheduleRetentionError(retention *durationpb.Duration) error {
	d := retention.AsDuration()
	if d < minScheduleRetention || d > maxScheduleRetention {
		return errInvalidArgument("retention_duration %s must be at least 6 hours and at most 366 days", d)
	}
	return nil
}

func (a *adminServer) CreateBackupSchedule(ctx context.Context, req *adminpb.CreateBackupScheduleRequest) (*adminpb.BackupSchedule, error) {
	parent, err := requireDatabaseName(req.GetParent())
	if err != nil {
		return nil, err
	}
	if !a.svc.engine.hasDatabase(parent) {
		return nil, errNotFound("Database not found: %s", parent)
	}
	id := req.GetBackupScheduleId()
	if err := validateScheduleID(id); err != nil {
		return nil, err
	}
	schedule := req.GetBackupSchedule()
	if schedule == nil {
		return nil, errInvalidArgument("backup_schedule is required")
	}
	spec := schedule.GetSpec()
	if spec == nil {
		return nil, errInvalidArgument("backup_schedule.spec is required")
	}
	cron := spec.GetCronSpec()
	if cron == nil || cron.GetText() == "" {
		return nil, errInvalidArgument("backup_schedule.spec must use a non-empty cron_spec")
	}
	if schedule.GetFullBackupSpec() == nil {
		return nil, errInvalidArgument("only full backup schedules are supported")
	}
	retention := schedule.GetRetentionDuration()
	if retention == nil {
		return nil, errInvalidArgument("retention_duration is required")
	}
	if err := scheduleRetentionError(retention); err != nil {
		return nil, err
	}
	enc := schedule.GetEncryptionConfig()
	if enc != nil && enc.GetEncryptionType() != adminpb.CreateBackupEncryptionConfig_GOOGLE_DEFAULT_ENCRYPTION {
		return nil, errInvalidArgument("unsupported encryption_config: only GOOGLE_DEFAULT_ENCRYPTION is supported")
	}
	name := parent + "/backupSchedules/" + id
	if _, exists := a.svc.backupSchedule(name); exists {
		return nil, errAlreadyExists("Backup schedule already exists: %s", name)
	}
	rec := &backupScheduleRecord{
		name:              name,
		spec:              spec,
		fullBackup:        true,
		retentionDuration: retention,
		encryptionConfig:  enc,
		updateTime:        nowUTC(),
	}
	a.svc.recordBackupSchedule(rec)
	return scheduleProtoOf(rec), nil
}

func (a *adminServer) GetBackupSchedule(ctx context.Context, req *adminpb.GetBackupScheduleRequest) (*adminpb.BackupSchedule, error) {
	if err := parseScheduleName(req.GetName()); err != nil {
		return nil, err
	}
	rec, ok := a.svc.backupSchedule(req.GetName())
	if !ok {
		return nil, errNotFound("Backup schedule not found: %s", req.GetName())
	}
	return scheduleProtoOf(rec), nil
}

func (a *adminServer) ListBackupSchedules(ctx context.Context, req *adminpb.ListBackupSchedulesRequest) (*adminpb.ListBackupSchedulesResponse, error) {
	parent, err := requireDatabaseName(req.GetParent())
	if err != nil {
		return nil, err
	}
	if !a.svc.engine.hasDatabase(parent) {
		return nil, errNotFound("Database not found: %s", parent)
	}
	page, next, err := paginateItems(a.svc.listBackupScheduleRecords(parent), req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*adminpb.BackupSchedule, 0, len(page))
	for _, rec := range page {
		out = append(out, scheduleProtoOf(rec))
	}
	return &adminpb.ListBackupSchedulesResponse{BackupSchedules: out, NextPageToken: next}, nil
}

func (a *adminServer) UpdateBackupSchedule(ctx context.Context, req *adminpb.UpdateBackupScheduleRequest) (*adminpb.BackupSchedule, error) {
	schedule := req.GetBackupSchedule()
	if schedule == nil {
		return nil, errInvalidArgument("backup_schedule is required")
	}
	if err := parseScheduleName(schedule.GetName()); err != nil {
		return nil, err
	}
	paths := req.GetUpdateMask().GetPaths()
	if len(paths) == 0 {
		return nil, errInvalidArgument("update_mask is required")
	}
	for _, p := range paths {
		if p != "spec" && p != "retention_duration" && p != "full_backup_spec" {
			return nil, errInvalidArgument("unsupported update mask path %q: only spec, retention_duration and full_backup_spec are updatable", p)
		}
	}
	rec, ok := a.svc.backupSchedule(schedule.GetName())
	if !ok {
		return nil, errNotFound("Backup schedule not found: %s", schedule.GetName())
	}
	for _, p := range paths {
		if err := a.applySchedulePath(rec, schedule, p); err != nil {
			return nil, err
		}
	}
	rec.updateTime = nowUTC()
	a.svc.recordBackupSchedule(rec)
	return scheduleProtoOf(rec), nil
}

// applySchedulePath applies one update-mask path to the record. The mask
// validation already ran; each path here validates its request value.
func (a *adminServer) applySchedulePath(rec *backupScheduleRecord, schedule *adminpb.BackupSchedule, path string) error {
	switch path {
	case "spec":
		spec := schedule.GetSpec()
		if spec == nil {
			return errInvalidArgument("backup_schedule.spec is required")
		}
		cron := spec.GetCronSpec()
		if cron == nil || cron.GetText() == "" {
			return errInvalidArgument("backup_schedule.spec must use a non-empty cron_spec")
		}
		rec.spec = spec
	case "retention_duration":
		retention := schedule.GetRetentionDuration()
		if retention == nil {
			return errInvalidArgument("retention_duration is required")
		}
		if err := scheduleRetentionError(retention); err != nil {
			return err
		}
		rec.retentionDuration = retention
	case "full_backup_spec":
		if schedule.GetFullBackupSpec() == nil {
			return errInvalidArgument("only full backup schedules are supported")
		}
		rec.fullBackup = true
	}
	return nil
}

func (a *adminServer) DeleteBackupSchedule(ctx context.Context, req *adminpb.DeleteBackupScheduleRequest) (*emptypb.Empty, error) {
	if err := parseScheduleName(req.GetName()); err != nil {
		return nil, err
	}
	if _, ok := a.svc.backupSchedule(req.GetName()); !ok {
		return nil, errNotFound("Backup schedule not found: %s", req.GetName())
	}
	a.svc.dropBackupScheduleRecord(req.GetName())
	return &emptypb.Empty{}, nil
}
