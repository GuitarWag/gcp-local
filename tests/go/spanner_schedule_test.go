package gcplocaltest

import (
	"context"
	"testing"
	"time"

	"cloud.google.com/go/spanner/admin/database/apiv1"
	adminpb "cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	"google.golang.org/api/iterator"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

const spannerScheduleInstance = "projects/local-project/instances/test"

func scheduleDatabaseName(dbID string) string {
	return spannerScheduleInstance + "/databases/" + dbID
}

// createScheduleDatabase makes a database the same way the admin emulator
// expects it (LRO-based create), returning the database path.
func createScheduleDatabase(t *testing.T, admin *database.DatabaseAdminClient, dbID string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	op, err := admin.CreateDatabase(ctx, &adminpb.CreateDatabaseRequest{
		Parent:          spannerScheduleInstance,
		CreateStatement: "CREATE DATABASE `" + dbID + "`",
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	if _, err := op.Wait(ctx); err != nil {
		t.Fatalf("CreateDatabase wait: %v", err)
	}
	return scheduleDatabaseName(dbID)
}

func fullBackupSchedule(cronText string, retention *durationpb.Duration, full bool) *adminpb.BackupSchedule {
	spec := &adminpb.BackupScheduleSpec{
		ScheduleSpec: &adminpb.BackupScheduleSpec_CronSpec{
			CronSpec: &adminpb.CrontabSpec{Text: cronText},
		},
	}
	s := &adminpb.BackupSchedule{
		Spec:              spec,
		RetentionDuration: retention,
	}
	if full {
		s.BackupTypeSpec = &adminpb.BackupSchedule_FullBackupSpec{FullBackupSpec: &adminpb.FullBackupSpec{}}
	} else {
		s.BackupTypeSpec = &adminpb.BackupSchedule_IncrementalBackupSpec{IncrementalBackupSpec: &adminpb.IncrementalBackupSpec{}}
	}
	return s
}

func scheduleCtx(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(context.Background(), 30*time.Second)
}

func TestSpannerSchedule(t *testing.T) {
	em := testutil.Start(t)
	admin := newDatabaseAdminClient(t, em)
	ctx, cancel := scheduleCtx(t)
	defer cancel()

	db := createScheduleDatabase(t, admin, "sched-crud")

	// Create + get round-trip.
	created, err := admin.CreateBackupSchedule(ctx, &adminpb.CreateBackupScheduleRequest{
		Parent:           db,
		BackupScheduleId: "b-sched",
		BackupSchedule:   fullBackupSchedule("30 08 * * *", &durationpb.Duration{Seconds: 86400}, true),
	})
	if err != nil {
		t.Fatalf("CreateBackupSchedule: %v", err)
	}
	wantName := db + "/backupSchedules/b-sched"
	if created.GetName() != wantName {
		t.Errorf("name = %q, want %q", created.GetName(), wantName)
	}
	if got := created.GetSpec().GetCronSpec().GetText(); got != "30 08 * * *" {
		t.Errorf("cron text = %q", got)
	}
	if got := created.GetRetentionDuration().AsDuration(); got != 24*time.Hour {
		t.Errorf("retention = %v, want 24h", got)
	}
	if created.GetUpdateTime() == nil {
		t.Errorf("update_time is nil, want set")
	}
	if created.GetFullBackupSpec() == nil {
		t.Errorf("full_backup_spec is nil, want present")
	}

	// Duplicate create → AlreadyExists.
	_, err = admin.CreateBackupSchedule(ctx, &adminpb.CreateBackupScheduleRequest{
		Parent:           db,
		BackupScheduleId: "b-sched",
		BackupSchedule:   fullBackupSchedule("30 08 * * *", &durationpb.Duration{Seconds: 86400}, true),
	})
	if status.Code(err) != codes.AlreadyExists {
		t.Errorf("duplicate create code = %v, want AlreadyExists (err: %v)", status.Code(err), err)
	}

	// Fetch by name and compare the spec.
	fetched, err := admin.GetBackupSchedule(ctx, &adminpb.GetBackupScheduleRequest{Name: wantName})
	if err != nil {
		t.Fatalf("GetBackupSchedule: %v", err)
	}
	if fetched.GetName() != wantName || fetched.GetSpec().GetCronSpec().GetText() != "30 08 * * *" {
		t.Errorf("fetched schedule = %+v", fetched)
	}

	// Missing database → NotFound.
	_, err = admin.CreateBackupSchedule(ctx, &adminpb.CreateBackupScheduleRequest{
		Parent:           scheduleDatabaseName("sched-missing"),
		BackupScheduleId: "b-sched",
		BackupSchedule:   fullBackupSchedule("30 08 * * *", &durationpb.Duration{Seconds: 86400}, true),
	})
	if status.Code(err) != codes.NotFound {
		t.Errorf("create in missing database code = %v, want NotFound (err: %v)", status.Code(err), err)
	}

	// Malformed parent: bogus string and an instance path without /databases/.
	for _, parent := range []string{"bogus", spannerScheduleInstance} {
		_, err = admin.CreateBackupSchedule(ctx, &adminpb.CreateBackupScheduleRequest{
			Parent:           parent,
			BackupScheduleId: "b-sched",
			BackupSchedule:   fullBackupSchedule("30 08 * * *", &durationpb.Duration{Seconds: 86400}, true),
		})
		if status.Code(err) != codes.InvalidArgument {
			t.Errorf("malformed parent %q code = %v, want InvalidArgument (err: %v)", parent, status.Code(err), err)
		}
	}

	// Incremental spec → InvalidArgument.
	_, err = admin.CreateBackupSchedule(ctx, &adminpb.CreateBackupScheduleRequest{
		Parent:           db,
		BackupScheduleId: "b-inc",
		BackupSchedule:   fullBackupSchedule("30 08 * * *", &durationpb.Duration{Seconds: 86400}, false),
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("incremental create code = %v, want InvalidArgument (err: %v)", status.Code(err), err)
	}

	// Retention 5h and 400d → InvalidArgument.
	for _, seconds := range []int64{5 * 3600, 400 * 86400} {
		_, err = admin.CreateBackupSchedule(ctx, &adminpb.CreateBackupScheduleRequest{
			Parent:           db,
			BackupScheduleId: "b-ret",
			BackupSchedule:   fullBackupSchedule("30 08 * * *", &durationpb.Duration{Seconds: seconds}, true),
		})
		if status.Code(err) != codes.InvalidArgument {
			t.Errorf("retention %ds code = %v, want InvalidArgument (err: %v)", seconds, status.Code(err), err)
		}
	}

	// List of two sorted by name, page_size 1 with next_page_token follow-up.
	listDB := createScheduleDatabase(t, admin, "sched-list")
	for _, id := range []string{"l-b", "l-a"} { // insert out of order
		_, err = admin.CreateBackupSchedule(ctx, &adminpb.CreateBackupScheduleRequest{
			Parent:           listDB,
			BackupScheduleId: id,
			BackupSchedule:   fullBackupSchedule("30 08 * * *", &durationpb.Duration{Seconds: 86400}, true),
		})
		if err != nil {
			t.Fatalf("CreateBackupSchedule %s: %v", id, err)
		}
	}
	page1 := admin.ListBackupSchedules(ctx, &adminpb.ListBackupSchedulesRequest{Parent: listDB, PageSize: 1})
	first, err := page1.Next()
	if err != nil {
		t.Fatalf("list page 1: %v", err)
	}
	if first.GetName() != listDB+"/backupSchedules/l-a" {
		t.Errorf("page 1 name = %q, want l-a", first.GetName())
	}
	token := page1.PageInfo().Token
	if token == "" {
		t.Fatal("expected next_page_token after page 1")
	}
	page2 := admin.ListBackupSchedules(ctx, &adminpb.ListBackupSchedulesRequest{
		Parent:    listDB,
		PageSize:  1,
		PageToken: token,
	})
	second, err := page2.Next()
	if err != nil {
		t.Fatalf("list page 2 follow-up: %v", err)
	}
	if second.GetName() != listDB+"/backupSchedules/l-b" {
		t.Errorf("follow-up name = %q, want l-b", second.GetName())
	}

	// Update retention_duration via FieldMask.
	retentionNow := &durationpb.Duration{Seconds: 43200}
	updated, err := admin.UpdateBackupSchedule(ctx, &adminpb.UpdateBackupScheduleRequest{
		BackupSchedule: &adminpb.BackupSchedule{
			Name:              wantName,
			RetentionDuration: retentionNow,
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_duration"}},
	})
	if err != nil {
		t.Fatalf("UpdateBackupSchedule: %v", err)
	}
	if got := updated.GetRetentionDuration().AsDuration(); got != 12*time.Hour {
		t.Errorf("updated retention = %v, want 12h", got)
	}

	// Bad mask path and missing mask → InvalidArgument.
	for _, mask := range []*fieldmaskpb.FieldMask{
		{Paths: []string{"bogus_path"}},
		{},
	} {
		_, err = admin.UpdateBackupSchedule(ctx, &adminpb.UpdateBackupScheduleRequest{
			BackupSchedule: &adminpb.BackupSchedule{
				Name:              wantName,
				RetentionDuration: retentionNow,
			},
			UpdateMask: mask,
		})
		if status.Code(err) != codes.InvalidArgument {
			t.Errorf("mask %+v code = %v, want InvalidArgument (err: %v)", mask, status.Code(err), err)
		}
	}

	// Delete then get → NotFound; delete again → NotFound.
	if err := admin.DeleteBackupSchedule(ctx, &adminpb.DeleteBackupScheduleRequest{Name: wantName}); err != nil {
		t.Fatalf("DeleteBackupSchedule: %v", err)
	}
	_, err = admin.GetBackupSchedule(ctx, &adminpb.GetBackupScheduleRequest{Name: wantName})
	if status.Code(err) != codes.NotFound {
		t.Errorf("get after delete code = %v, want NotFound (err: %v)", status.Code(err), err)
	}
	err = admin.DeleteBackupSchedule(ctx, &adminpb.DeleteBackupScheduleRequest{Name: wantName})
	if status.Code(err) != codes.NotFound {
		t.Errorf("second delete code = %v, want NotFound (err: %v)", status.Code(err), err)
	}
}

func TestSpannerScheduleDropDeletes(t *testing.T) {
	em := testutil.Start(t)
	admin := newDatabaseAdminClient(t, em)
	ctx, cancel := scheduleCtx(t)
	defer cancel()

	db := createScheduleDatabase(t, admin, "sched-drop")
	wantName := db + "/backupSchedules/b-drop"
	_, err := admin.CreateBackupSchedule(ctx, &adminpb.CreateBackupScheduleRequest{
		Parent:           db,
		BackupScheduleId: "b-drop",
		BackupSchedule:   fullBackupSchedule("30 08 * * *", &durationpb.Duration{Seconds: 86400}, true),
	})
	if err != nil {
		t.Fatalf("CreateBackupSchedule: %v", err)
	}
	if err := admin.DropDatabase(ctx, &adminpb.DropDatabaseRequest{Database: db}); err != nil {
		t.Fatalf("DropDatabase: %v", err)
	}
	_, err = admin.GetBackupSchedule(ctx, &adminpb.GetBackupScheduleRequest{Name: wantName})
	if status.Code(err) != codes.NotFound {
		t.Errorf("GetBackupSchedule after drop code = %v, want NotFound (err: %v)", status.Code(err), err)
	}

	db2 := createScheduleDatabase(t, admin, "sched-drop")
	it := admin.ListBackupSchedules(ctx, &adminpb.ListBackupSchedulesRequest{Parent: db2})
	kept := make([]*adminpb.BackupSchedule, 0)
	for page, err := it.Next(); err != iterator.Done; page, err = it.Next() {
		if err != nil {
			t.Fatalf("ListBackupSchedules after recreate: %v", err)
		}
		kept = append(kept, page)
	}
	if len(kept) != 0 {
		t.Errorf("ListBackupSchedules after recreate = %v, want empty", kept)
	}
	_, err = admin.GetBackupSchedule(ctx, &adminpb.GetBackupScheduleRequest{Name: wantName})
	if status.Code(err) != codes.NotFound {
		t.Errorf("GetBackupSchedule after recreate code = %v, want NotFound (err: %v)", status.Code(err), err)
	}
}
