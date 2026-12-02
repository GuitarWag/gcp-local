package gcplocaltest

// spanner_admin_test.go: behavioral coverage of the Spanner admin surface
// (list/update, backup lifecycle, copy, restore, roles) through the real
// cloud.google.com/go/spanner admin SDK against the emulator.

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"cloud.google.com/go/longrunning/autogen/longrunningpb"
	"cloud.google.com/go/spanner"
	"cloud.google.com/go/spanner/admin/database/apiv1"
	adminpb "cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	"google.golang.org/api/iterator"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

const adminInstance = "projects/local-project/instances/test"

// songsDDL mirrors the table in spanner_test.go.
const songsDDL = `CREATE TABLE songs (
	songId INT64 NOT NULL,
	title STRING(1024),
	artist STRING(1024),
	released TIMESTAMP,
	duration INT64,
	playCount INT64,
	rating FLOAT64,
	liked BOOL,
	data BYTES(MAX),
	lyrics NUMERIC
) PRIMARY KEY (songId)`

func newSpannerClientFor(t *testing.T, em *testutil.Emulator, dbName string) *spanner.Client {
	t.Helper()
	t.Setenv("SPANNER_EMULATOR_HOST", em.Host)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, err := spanner.NewClient(ctx, dbName)
	if err != nil {
		t.Fatalf("spanner client: %v", err)
	}
	t.Cleanup(client.Close)
	return client
}

// seedDatabase creates a database with the songs table and returns its name.
// Rows are added by the caller through the data path client.
func seedDatabase(t *testing.T, em *testutil.Emulator, admin *database.DatabaseAdminClient, id string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	op, err := admin.CreateDatabase(ctx, &adminpb.CreateDatabaseRequest{
		Parent:          adminInstance,
		CreateStatement: "CREATE DATABASE `" + id + "`",
		ExtraStatements: []string{songsDDL},
	})
	if err != nil {
		t.Fatalf("CreateDatabase %s: %v", id, err)
	}
	db, err := op.Wait(ctx)
	if err != nil {
		t.Fatalf("CreateDatabase %s wait: %v", id, err)
	}
	if db == nil || db.GetName() == "" {
		t.Fatalf("CreateDatabase %s returned an empty database: %+v", id, db)
	}
	return db.GetName()
}

// seedSongs inserts two rows with known values via the data path.
func seedSongs(t *testing.T, client *spanner.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := client.Apply(ctx, []*spanner.Mutation{
		spanner.Insert("songs",
			[]string{"songId", "title", "artist"},
			[]any{int64(1), "Song One", "The Emulators"}),
		spanner.Insert("songs",
			[]string{"songId", "title", "artist"},
			[]any{int64(2), "Song Two", "Second Band"}),
	})
	if err != nil {
		t.Fatalf("seed rows: %v", err)
	}
}

type songRow struct {
	ID    int64
	Title string
}

// readSongs reads every song row via ExecuteSql.
func readSongs(t *testing.T, em *testutil.Emulator, dbName string) []songRow {
	t.Helper()
	client := newSpannerClientFor(t, em, dbName)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	it := client.Single().Query(ctx, spanner.Statement{
		SQL: "SELECT songId, title FROM songs ORDER BY songId",
	})
	return mustRows(t, it)
}

func mustRows(t *testing.T, it *spanner.RowIterator) []songRow {
	t.Helper()
	type songRowNarrow struct {
		ID    int64
		Title string
	}
	got, err := readAllRows[songRowNarrow](it, func(r *spanner.Row) (songRowNarrow, error) {
		var s songRowNarrow
		if err := r.Columns(&s.ID, &s.Title); err != nil {
			return songRowNarrow{}, err
		}
		return s, nil
	})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	out := make([]songRow, 0, len(got))
	for _, r := range got {
		out = append(out, songRow{ID: r.ID, Title: r.Title})
	}
	return out
}

// ---------------------------------------------------------------------------
// 1. ListDatabases: instance lists the seeded databases, sorted by name
// ---------------------------------------------------------------------------

func TestSpannerDatabaseAdminListDatabases(t *testing.T) {
	em := testutil.Start(t)
	admin := newDatabaseAdminClient(t, em)
	nameA := seedDatabase(t, em, admin, "list-a")
	nameB := seedDatabase(t, em, admin, "list-b")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// page_size=1: every Next() advances one page via next_page_token.
	it := admin.ListDatabases(ctx, &adminpb.ListDatabasesRequest{
		Parent:   adminInstance,
		PageSize: 1,
	})
	var names []string
	for {
		db, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			t.Fatalf("ListDatabases: %v", err)
		}
		names = append(names, db.GetName())
	}
	if !slices.Equal(names, []string{nameA, nameB}) {
		t.Errorf("ListDatabases = %v, want sorted [%s, %s]", names, nameA, nameB)
	}
}

// ---------------------------------------------------------------------------
// 2. UpdateDatabase: flag round-trips; mask and missing database rejected
// ---------------------------------------------------------------------------

func TestSpannerDatabaseAdminUpdateDatabase(t *testing.T) {
	em := testutil.Start(t)
	admin := newDatabaseAdminClient(t, em)
	dbName := seedDatabase(t, em, admin, "update-db")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	op, err := admin.UpdateDatabase(ctx, &adminpb.UpdateDatabaseRequest{
		Database: &adminpb.Database{Name: dbName, EnableDropProtection: true},
		UpdateMask: &fieldmaskpb.FieldMask{
			Paths: []string{"enable_drop_protection"},
		},
	})
	if err != nil {
		t.Fatalf("UpdateDatabase: %v", err)
	}
	updated, err := op.Wait(ctx)
	if err != nil {
		t.Fatalf("UpdateDatabase wait: %v", err)
	}
	if !updated.GetEnableDropProtection() {
		t.Errorf("EnableDropProtection = false after update, want true")
	}
	if updated.GetName() != dbName {
		t.Errorf("name = %s, want %s", updated.GetName(), dbName)
	}

	// GetDatabase reflects the flag.
	got, err := admin.GetDatabase(ctx, &adminpb.GetDatabaseRequest{Name: dbName})
	if err != nil {
		t.Fatalf("GetDatabase: %v", err)
	}
	if !got.GetEnableDropProtection() {
		t.Errorf("GetDatabase EnableDropProtection = false, want true")
	}

	// Wrong mask path → INVALID_ARGUMENT.
	_, err = admin.UpdateDatabase(ctx, &adminpb.UpdateDatabaseRequest{
		Database: &adminpb.Database{Name: dbName, EnableDropProtection: true},
		UpdateMask: &fieldmaskpb.FieldMask{
			Paths: []string{"version_retention_period"},
		},
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("wrong mask code = %v, want InvalidArgument (err: %v)", status.Code(err), err)
	}

	// Missing database → NOT_FOUND.
	_, err = admin.UpdateDatabase(ctx, &adminpb.UpdateDatabaseRequest{
		Database: &adminpb.Database{Name: adminInstance + "/databases/missing", EnableDropProtection: true},
		UpdateMask: &fieldmaskpb.FieldMask{
			Paths: []string{"enable_drop_protection"},
		},
	})
	if status.Code(err) != codes.NotFound {
		t.Errorf("missing db code = %v, want NotFound (err: %v)", status.Code(err), err)
	}
}

// ---------------------------------------------------------------------------
// 3. Backup lifecycle: create → get → list (filters) → update → delete
// ---------------------------------------------------------------------------

func TestSpannerDatabaseAdminBackupLifecycle(t *testing.T) {
	em := testutil.Start(t)
	admin := newDatabaseAdminClient(t, em)
	dbName := seedDatabase(t, em, admin, "backup-db")
	seedSongs(t, newSpannerClientFor(t, em, dbName))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	backupName := adminInstance + "/backups/backup-a"
	expireAt := time.Now().UTC().Add(24 * time.Hour)
	op, err := admin.CreateBackup(ctx, &adminpb.CreateBackupRequest{
		Parent:   adminInstance,
		BackupId: "backup-a",
		Backup: &adminpb.Backup{
			Database:   dbName,
			ExpireTime: timestamppb.New(expireAt),
		},
	})
	if err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}
	if op == nil || !op.Done() {
		t.Errorf("CreateBackup operation not done")
	}
	bk, err := op.Wait(ctx)
	if err != nil {
		t.Fatalf("CreateBackup wait: %v", err)
	}
	if bk.GetState() != adminpb.Backup_READY {
		t.Errorf("backup state = %v, want READY", bk.GetState())
	}
	if bk.GetName() != backupName {
		t.Errorf("backup name = %s, want %s", bk.GetName(), backupName)
	}

	// GetBackup: READY, create_time/expire_time/size_bytes set, GOOGLE_DEFAULT.
	got, err := admin.GetBackup(ctx, &adminpb.GetBackupRequest{Name: backupName})
	if err != nil {
		t.Fatalf("GetBackup: %v", err)
	}
	if got.GetState() != adminpb.Backup_READY {
		t.Errorf("GetBackup state = %v, want READY", got.GetState())
	}
	if got.GetCreateTime() == nil {
		t.Errorf("GetBackup create_time is unset")
	}
	if got.GetExpireTime() == nil {
		t.Errorf("GetBackup expire_time is unset")
	}
	if got.GetSizeBytes() <= 0 {
		t.Errorf("GetBackup size_bytes = %d, want > 0", got.GetSizeBytes())
	}
	if got.GetEncryptionInfo() == nil || got.GetEncryptionInfo().GetEncryptionType() != adminpb.EncryptionInfo_GOOGLE_DEFAULT_ENCRYPTION {
		t.Errorf("GetBackup encryption_info = %+v, want GOOGLE_DEFAULT_ENCRYPTION", got.GetEncryptionInfo())
	}

	// ListBackups filters: name: contains, database: contains, state: equality.
	for _, filter := range []string{"name:backup-a", "database:backup-db", "state:READY"} {
		it := admin.ListBackups(ctx, &adminpb.ListBackupsRequest{
			Parent: adminInstance,
			Filter: filter,
		})
		var found bool
		for {
			b, err := it.Next()
			if errors.Is(err, iterator.Done) {
				break
			}
			if err != nil {
				t.Fatalf("ListBackups(%s): %v", filter, err)
			}
			if b.GetName() == backupName {
				found = true
			}
		}
		if !found {
			t.Errorf("filter %q: backup %s not found", filter, backupName)
		}
	}

	// Bad expression → INVALID_ARGUMENT.
	it := admin.ListBackups(ctx, &adminpb.ListBackupsRequest{
		Parent: adminInstance,
		Filter: "(name:backup-a)",
	})
	if _, err := it.Next(); status.Code(err) != codes.InvalidArgument {
		t.Errorf("bad filter code = %v, want InvalidArgument (err: %v)", status.Code(err), err)
	}

	// UpdateBackup: expire_time only; bad mask path and out-of-bounds rejected.
	badUpdate, err := admin.UpdateBackup(ctx, &adminpb.UpdateBackupRequest{
		Backup: &adminpb.Backup{
			Name:       backupName,
			ExpireTime: timestamppb.New(time.Now().UTC().Add(48 * time.Hour)),
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"size_bytes"}},
	})
	_ = badUpdate
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("bad mask code = %v, want InvalidArgument (err: %v)", status.Code(err), err)
	}
	_, err = admin.UpdateBackup(ctx, &adminpb.UpdateBackupRequest{
		Backup: &adminpb.Backup{
			Name:       backupName,
			ExpireTime: timestamppb.New(time.Now().UTC().Add(2 * time.Hour)),
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"expire_time"}},
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("out-of-bounds expire_time code = %v, want InvalidArgument (err: %v)", status.Code(err), err)
	}

	newExpire := time.Now().UTC().Add(48 * time.Hour)
	updated, err := admin.UpdateBackup(ctx, &adminpb.UpdateBackupRequest{
		Backup: &adminpb.Backup{
			Name:       backupName,
			ExpireTime: timestamppb.New(newExpire),
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"expire_time"}},
	})
	if err != nil {
		t.Fatalf("UpdateBackup: %v", err)
	}
	if !updated.GetExpireTime().AsTime().Equal(newExpire) {
		t.Errorf("expire_time = %v, want %v", updated.GetExpireTime().AsTime(), newExpire)
	}

	// DeleteBackup then GetBackup → NOT_FOUND.
	if err := admin.DeleteBackup(ctx, &adminpb.DeleteBackupRequest{Name: backupName}); err != nil {
		t.Fatalf("DeleteBackup: %v", err)
	}
	_, err = admin.GetBackup(ctx, &adminpb.GetBackupRequest{Name: backupName})
	if status.Code(err) != codes.NotFound {
		t.Errorf("GetBackup after delete code = %v, want NotFound (err: %v)", status.Code(err), err)
	}
}

// ---------------------------------------------------------------------------
// 4. CopyBackup: destination exists, expire_time bounds enforced
// ---------------------------------------------------------------------------

func TestSpannerDatabaseAdminCopyBackup(t *testing.T) {
	em := testutil.Start(t)
	admin := newDatabaseAdminClient(t, em)
	dbName := seedDatabase(t, em, admin, "copy-db")
	seedSongs(t, newSpannerClientFor(t, em, dbName))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	srcName := adminInstance + "/backups/copy-source"
	op, err := admin.CreateBackup(ctx, &adminpb.CreateBackupRequest{
		Parent:   adminInstance,
		BackupId: "copy-source",
		Backup: &adminpb.Backup{
			Database:   dbName,
			ExpireTime: timestamppb.New(time.Now().UTC().Add(24 * time.Hour)),
		},
	})
	if err != nil {
		t.Fatalf("CreateBackup source: %v", err)
	}
	if _, err := op.Wait(ctx); err != nil {
		t.Fatalf("CreateBackup source wait: %v", err)
	}

	dstName := adminInstance + "/backups/copy-dest"
	copyOp, err := admin.CopyBackup(ctx, &adminpb.CopyBackupRequest{
		Parent:       adminInstance,
		BackupId:     "copy-dest",
		SourceBackup: srcName,
		ExpireTime:   timestamppb.New(time.Now().UTC().Add(48 * time.Hour)),
	})
	if err != nil {
		t.Fatalf("CopyBackup: %v", err)
	}
	dest, err := copyOp.Wait(ctx)
	if err != nil {
		t.Fatalf("CopyBackup wait: %v", err)
	}
	if dest.GetName() != dstName {
		t.Errorf("destination backup name = %s, want %s", dest.GetName(), dstName)
	}

	// Both backups listed.
	it := admin.ListBackups(ctx, &adminpb.ListBackupsRequest{
		Parent: adminInstance,
		Filter: "name:copy-",
	})
	var listed []string
	for {
		b, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			t.Fatalf("ListBackups: %v", err)
		}
		listed = append(listed, b.GetName())
	}
	if !slices.Contains(listed, srcName) || !slices.Contains(listed, dstName) {
		t.Errorf("ListBackups contains %v, want both %s and %s", listed, srcName, dstName)
	}

	// Out-of-bounds expire_time (before source create time + 6h) → INVALID_ARGUMENT.
	_, err = admin.CopyBackup(ctx, &adminpb.CopyBackupRequest{
		Parent:       adminInstance,
		BackupId:     "copy-too-soon",
		SourceBackup: srcName,
		ExpireTime:   timestamppb.New(time.Now().UTC().Add(2 * time.Hour)),
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("out-of-bounds copy code = %v, want InvalidArgument (err: %v)", status.Code(err), err)
	}

	// A copy carries the backup-time state, not later source writes.
	srcBackup, err := admin.GetBackup(ctx, &adminpb.GetBackupRequest{Name: srcName})
	if err != nil {
		t.Fatalf("GetBackup source: %v", err)
	}
	client := newSpannerClientFor(t, em, dbName)
	_, err = client.Apply(ctx, []*spanner.Mutation{
		spanner.Insert("songs",
			[]string{"songId", "title", "artist"},
			[]any{int64(3), "Song Three", "Late Band"}),
	})
	if err != nil {
		t.Fatalf("insert late row: %v", err)
	}

	snapName := adminInstance + "/backups/copy-snapshot"
	snapOp, err := admin.CopyBackup(ctx, &adminpb.CopyBackupRequest{
		Parent:       adminInstance,
		BackupId:     "copy-snapshot",
		SourceBackup: srcName,
		ExpireTime:   timestamppb.New(time.Now().UTC().Add(48 * time.Hour)),
	})
	if err != nil {
		t.Fatalf("CopyBackup after late row: %v", err)
	}
	snapDest, err := snapOp.Wait(ctx)
	if err != nil {
		t.Fatalf("CopyBackup after late row wait: %v", err)
	}
	if !snapDest.GetVersionTime().AsTime().Equal(srcBackup.GetVersionTime().AsTime()) {
		t.Errorf("copy version_time = %v, want source backup's %v", snapDest.GetVersionTime().AsTime(), srcBackup.GetVersionTime().AsTime())
	}

	// Restore the copy into a fresh database: it must carry the backup-time state.
	snapTarget := adminInstance + "/databases/copy-restored"
	restoreOp, err := admin.RestoreDatabase(ctx, &adminpb.RestoreDatabaseRequest{
		Parent:     adminInstance,
		DatabaseId: "copy-restored",
		Source:     &adminpb.RestoreDatabaseRequest_Backup{Backup: snapName},
	})
	if err != nil {
		t.Fatalf("RestoreDatabase copy: %v", err)
	}
	if _, err := restoreOp.Wait(ctx); err != nil {
		t.Fatalf("RestoreDatabase copy wait: %v", err)
	}
	rows := readSongs(t, em, snapTarget)
	if len(rows) != 2 {
		t.Fatalf("restored rows = %v, want 2 rows", rows)
	}
	if rows[0].ID != 1 || rows[0].Title != "Song One" || rows[1].ID != 2 || rows[1].Title != "Song Two" {
		t.Errorf("restored rows = %v, want [1 Song One, 2 Song Two]", rows)
	}

	// Drop the source database after the backup was taken: the copy must still succeed.
	if err := admin.DropDatabase(ctx, &adminpb.DropDatabaseRequest{Database: dbName}); err != nil {
		t.Fatalf("DropDatabase source: %v", err)
	}
	dropOp, err := admin.CopyBackup(ctx, &adminpb.CopyBackupRequest{
		Parent:       adminInstance,
		BackupId:     "copy-after-drop",
		SourceBackup: srcName,
		ExpireTime:   timestamppb.New(time.Now().UTC().Add(48 * time.Hour)),
	})
	if err != nil {
		t.Fatalf("CopyBackup after source drop: %v", err)
	}
	if _, err := dropOp.Wait(ctx); err != nil {
		t.Fatalf("CopyBackup after source drop wait: %v", err)
	}
}

// ---------------------------------------------------------------------------
// 5. RestoreDatabase: rows read back; same target → FAILED_PRECONDITION;
//    restore after delete → NOT_FOUND
// ---------------------------------------------------------------------------

func TestSpannerDatabaseAdminRestoreDatabase(t *testing.T) {
	em := testutil.Start(t)
	admin := newDatabaseAdminClient(t, em)
	dbName := seedDatabase(t, em, admin, "restore-db")
	seedSongs(t, newSpannerClientFor(t, em, dbName))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	backupName := adminInstance + "/backups/restore-backup"
	op, err := admin.CreateBackup(ctx, &adminpb.CreateBackupRequest{
		Parent:   adminInstance,
		BackupId: "restore-backup",
		Backup: &adminpb.Backup{
			Database:   dbName,
			ExpireTime: timestamppb.New(time.Now().UTC().Add(24 * time.Hour)),
		},
	})
	if err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}
	if _, err := op.Wait(ctx); err != nil {
		t.Fatalf("CreateBackup wait: %v", err)
	}

	targetName := adminInstance + "/databases/restored-db"
	restoreOp, err := admin.RestoreDatabase(ctx, &adminpb.RestoreDatabaseRequest{
		Parent:     adminInstance,
		DatabaseId: "restored-db",
		Source:     &adminpb.RestoreDatabaseRequest_Backup{Backup: backupName},
	})
	if err != nil {
		t.Fatalf("RestoreDatabase: %v", err)
	}
	restored, err := restoreOp.Wait(ctx)
	if err != nil {
		t.Fatalf("RestoreDatabase wait: %v", err)
	}
	if restored == nil || restored.GetName() != targetName {
		t.Fatalf("restored name = %+v, want %s", restored, targetName)
	}
	if restored.GetState() != adminpb.Database_READY {
		t.Errorf("restored state = %v, want READY", restored.GetState())
	}

	// Data path read-back of the restored database.
	rows := readSongs(t, em, targetName)
	if len(rows) != 2 {
		t.Fatalf("restored rows = %v, want 2 rows", rows)
	}
	if rows[0].ID != 1 || rows[0].Title != "Song One" || rows[1].ID != 2 || rows[1].Title != "Song Two" {
		t.Errorf("restored rows = %v, want [1 Song One, 2 Song Two]", rows)
	}

	// Restore into the existing target → FAILED_PRECONDITION.
	_, err = admin.RestoreDatabase(ctx, &adminpb.RestoreDatabaseRequest{
		Parent:     adminInstance,
		DatabaseId: "restored-db",
		Source:     &adminpb.RestoreDatabaseRequest_Backup{Backup: backupName},
	})
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("restore into existing target code = %v, want FailedPrecondition (err: %v)", status.Code(err), err)
	}

	// Delete the backup, then restore from it → NOT_FOUND.
	if err := admin.DeleteBackup(ctx, &adminpb.DeleteBackupRequest{Name: backupName}); err != nil {
		t.Fatalf("DeleteBackup: %v", err)
	}
	_, err = admin.RestoreDatabase(ctx, &adminpb.RestoreDatabaseRequest{
		Parent:     adminInstance,
		DatabaseId: "restored-again",
		Source:     &adminpb.RestoreDatabaseRequest_Backup{Backup: backupName},
	})
	if status.Code(err) != codes.NotFound {
		t.Errorf("restore from deleted backup code = %v, want NotFound (err: %v)", status.Code(err), err)
	}
}

// ---------------------------------------------------------------------------
// 4b. ListDatabaseRoles: empty list over an existing database; bad parent
//     rejected
// ---------------------------------------------------------------------------

func TestSpannerDatabaseAdminListDatabaseRoles(t *testing.T) {
	em := testutil.Start(t)
	admin := newDatabaseAdminClient(t, em)
	dbName := seedDatabase(t, em, admin, "roles-db")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Existing database: the emulator has no CREATE ROLE support, so the
	// wire shape is an empty list with real pagination.
	it := admin.ListDatabaseRoles(ctx, &adminpb.ListDatabaseRolesRequest{Parent: dbName})
	count := 0
	for {
		r, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			t.Fatalf("ListDatabaseRoles: %v", err)
		}
		if r.GetName() == "" {
			t.Errorf("role has empty name")
		}
		count++
	}
	if count != 0 {
		t.Errorf("ListDatabaseRoles returned %d roles, want empty", count)
	}

	// Bad parent → INVALID_ARGUMENT.
	it = admin.ListDatabaseRoles(ctx, &adminpb.ListDatabaseRolesRequest{Parent: adminInstance})
	if _, err := it.Next(); status.Code(err) != codes.InvalidArgument {
		t.Errorf("instance parent code = %v, want InvalidArgument (err: %v)", status.Code(err), err)
	}

	// Database must exist → NOT_FOUND.
	it = admin.ListDatabaseRoles(ctx, &adminpb.ListDatabaseRolesRequest{
		Parent: adminInstance + "/databases/missing",
	})
	if _, err := it.Next(); status.Code(err) != codes.NotFound {
		t.Errorf("missing database code = %v, want NotFound (err: %v)", status.Code(err), err)
	}
}

// ---------------------------------------------------------------------------
// 5. Pinned create_time: GetDatabase returns the recorded time
// ---------------------------------------------------------------------------

func TestSpannerDatabaseAdminPinnedCreateTime(t *testing.T) {
	em := testutil.Start(t)
	admin := newDatabaseAdminClient(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	op, err := admin.CreateDatabase(ctx, &adminpb.CreateDatabaseRequest{
		Parent:          adminInstance,
		CreateStatement: "CREATE DATABASE `pinned-db`",
		ExtraStatements: []string{songsDDL},
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	db, err := op.Wait(ctx)
	if err != nil {
		t.Fatalf("CreateDatabase wait: %v", err)
	}
	if db.GetCreateTime() == nil {
		t.Fatalf("CreateDatabase response is missing create_time")
	}

	got, err := admin.GetDatabase(ctx, &adminpb.GetDatabaseRequest{Name: db.GetName()})
	if err != nil {
		t.Fatalf("GetDatabase: %v", err)
	}
	if got.GetCreateTime() == nil {
		t.Fatalf("GetDatabase create_time missing")
	}
	if !got.GetCreateTime().AsTime().Equal(db.GetCreateTime().AsTime()) {
		t.Errorf("GetDatabase create_time = %v, want the recorded %v",
			got.GetCreateTime().AsTime(), db.GetCreateTime().AsTime())
	}
}

// ---------------------------------------------------------------------------
// ListDatabaseOperations / ListBackupOperations: recorded LROs, done=true
// ---------------------------------------------------------------------------

func TestSpannerDatabaseAdminListOperations(t *testing.T) {
	em := testutil.Start(t)
	admin := newDatabaseAdminClient(t, em)
	dbName := seedDatabase(t, em, admin, "ops-db")
	seedSongs(t, newSpannerClientFor(t, em, dbName))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// CreateDatabase already recorded an operation; RestoreDatabase adds
	// another database-level operation.
	backupName := adminInstance + "/backups/ops-backup"
	op, err := admin.CreateBackup(ctx, &adminpb.CreateBackupRequest{
		Parent:   adminInstance,
		BackupId: "ops-backup",
		Backup: &adminpb.Backup{
			Database:   dbName,
			ExpireTime: timestamppb.New(time.Now().UTC().Add(24 * time.Hour)),
		},
	})
	if err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}
	if _, err := op.Wait(ctx); err != nil {
		t.Fatalf("CreateBackup wait: %v", err)
	}
	restoreOp, err := admin.RestoreDatabase(ctx, &adminpb.RestoreDatabaseRequest{
		Parent:     adminInstance,
		DatabaseId: "ops-restored",
		Source:     &adminpb.RestoreDatabaseRequest_Backup{Backup: backupName},
	})
	if err != nil {
		t.Fatalf("RestoreDatabase: %v", err)
	}
	if _, err := restoreOp.Wait(ctx); err != nil {
		t.Fatalf("RestoreDatabase wait: %v", err)
	}

	// ListDatabaseOperations returns the database-level operations.
	it := admin.ListDatabaseOperations(ctx, &adminpb.ListDatabaseOperationsRequest{
		Parent: adminInstance,
	})
	var ops []*longrunningpb.Operation
	for {
		op, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			t.Fatalf("ListDatabaseOperations: %v", err)
		}
		ops = append(ops, op)
	}
	if len(ops) != 2 {
		t.Fatalf("ListDatabaseOperations returned %d operations, want 2: %v", len(ops), ops)
	}
	for _, op := range ops {
		if !op.GetDone() {
			t.Errorf("operation %s is not done", op.GetName())
		}
	}

	// filter done:true returns them.
	it = admin.ListDatabaseOperations(ctx, &adminpb.ListDatabaseOperationsRequest{
		Parent: adminInstance,
		Filter: "done:true",
	})
	count := 0
	for {
		_, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			t.Fatalf("ListDatabaseOperations(done:true): %v", err)
		}
		count++
	}
	if count != len(ops) {
		t.Errorf("done:true filter returned %d operations, want %d", count, len(ops))
	}

	// bad metadata.@type filter → INVALID_ARGUMENT.
	it = admin.ListDatabaseOperations(ctx, &adminpb.ListDatabaseOperationsRequest{
		Parent: adminInstance,
		Filter: "metadata.@type=",
	})
	if _, err := it.Next(); status.Code(err) != codes.InvalidArgument {
		t.Errorf("bad metadata filter code = %v, want InvalidArgument (err: %v)", status.Code(err), err)
	}

	// ListBackupOperations (also wired) returns the backup operation, done.
	it = admin.ListBackupOperations(ctx, &adminpb.ListBackupOperationsRequest{
		Parent: adminInstance,
	})
	var backupOps []*longrunningpb.Operation
	for {
		op, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			t.Fatalf("ListBackupOperations: %v", err)
		}
		backupOps = append(backupOps, op)
	}
	if len(backupOps) != 1 {
		t.Fatalf("ListBackupOperations returned %d operations, want 1: %v", len(backupOps), backupOps)
	}
	if !backupOps[0].GetDone() {
		t.Errorf("backup operation %s is not done", backupOps[0].GetName())
	}

	// Bad parent shape -> INVALID_ARGUMENT (parent must be an instance path).
	it = admin.ListDatabaseOperations(ctx, &adminpb.ListDatabaseOperationsRequest{
		Parent: "bogus",
	})
	if _, err := it.Next(); status.Code(err) != codes.InvalidArgument {
		t.Errorf("ListDatabaseOperations bogus parent code = %v, want InvalidArgument (err: %v)", status.Code(err), err)
	}
	it = admin.ListDatabaseOperations(ctx, &adminpb.ListDatabaseOperationsRequest{
		Parent: dbName, // full database name is not an instance parent
	})
	if _, err := it.Next(); status.Code(err) != codes.InvalidArgument {
		t.Errorf("ListDatabaseOperations full database name code = %v, want InvalidArgument (err: %v)", status.Code(err), err)
	}
	it = admin.ListBackupOperations(ctx, &adminpb.ListBackupOperationsRequest{
		Parent: "bogus",
	})
	if _, err := it.Next(); status.Code(err) != codes.InvalidArgument {
		t.Errorf("ListBackupOperations bogus parent code = %v, want InvalidArgument (err: %v)", status.Code(err), err)
	}
	it = admin.ListBackupOperations(ctx, &adminpb.ListBackupOperationsRequest{
		Parent: dbName, // full database name is not an instance parent
	})
	if _, err := it.Next(); status.Code(err) != codes.InvalidArgument {
		t.Errorf("ListBackupOperations full database name code = %v, want InvalidArgument (err: %v)", status.Code(err), err)
	}
}
