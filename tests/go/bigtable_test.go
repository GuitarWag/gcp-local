package gcplocaltest

import (
	"context"
	"encoding/binary"
	"os"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/bigtable"
	btapb "cloud.google.com/go/bigtable/admin/apiv2/adminpb"
	iampb "cloud.google.com/go/iam/apiv1/iampb"
	"google.golang.org/genproto/googleapis/type/expr"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

// bigtableClients dials the emulator using BIGTABLE_EMULATOR_HOST (the same
// path real users take) and returns a data + admin client pair.
func bigtableClients(t *testing.T) (*bigtable.Client, *bigtable.AdminClient) {
	t.Helper()
	em := testutil.Start(t)
	t.Setenv("BIGTABLE_EMULATOR_HOST", em.Host)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	data, err := bigtable.NewClient(ctx, "testproj", "testinst")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = data.Close() })
	admin, err := bigtable.NewAdminClient(ctx, "testproj", "testinst")
	if err != nil {
		t.Fatalf("NewAdminClient: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	return data, admin
}

func mustTable(t *testing.T, admin *bigtable.AdminClient, name string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := admin.CreateTable(ctx, name); err != nil {
		if status.Code(err) == codes.AlreadyExists {
			return
		}
		t.Fatalf("CreateTable(%s): %v", name, err)
	}
	if err := admin.CreateColumnFamily(ctx, name, "cf"); err != nil {
		t.Fatalf("CreateColumnFamily: %v", err)
	}
}

func TestBigtableWriteReadRoundTripTimestamps(t *testing.T) {
	data, admin := bigtableClients(t)
	mustTable(t, admin, "rt")
	tbl := data.Open("rt")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Write with an explicit timestamp and one with server time.
	mut := bigtable.NewMutation()
	mut.Set("cf", "a", 1_000_000, []byte("v-a1"))
	mut.Set("cf", "b", bigtable.ServerTime, []byte("v-b1"))
	if err := tbl.Apply(ctx, "row1", mut); err != nil {
		t.Fatalf("Apply row1: %v", err)
	}
	mut2 := bigtable.NewMutation()
	mut2.Set("cf", "a", 2_000_000, []byte("v-a2"))
	if err := tbl.Apply(ctx, "row2", mut2); err != nil {
		t.Fatalf("Apply row2: %v", err)
	}

	row, err := tbl.ReadRow(ctx, "row1")
	if err != nil {
		t.Fatalf("ReadRow row1: %v", err)
	}
	if got := string(row["cf"][0].Value); got != "v-a1" {
		t.Errorf("row1 cf:a value = %q, want %q", got, "v-a1")
	}
	if got := row["cf"][0].Timestamp; got != 1_000_000 {
		t.Errorf("row1 cf:a timestamp = %d, want 1000000", got)
	}
	// Server-time cell must carry a positive millisecond-granular timestamp.
	if got := row["cf"][1].Timestamp; got <= 0 || got%1000 != 0 {
		t.Errorf("row1 cf:b server timestamp = %d, want positive ms multiple", got)
	}

	row2, err := tbl.ReadRow(ctx, "row2")
	if err != nil {
		t.Fatalf("ReadRow row2: %v", err)
	}
	if got := string(row2["cf"][0].Value); got != "v-a2" {
		t.Errorf("row2 cf:a value = %q, want v-a2", got)
	}
	if got := row2["cf"][0].Timestamp; got != 2_000_000 {
		t.Errorf("row2 cf:a timestamp = %d, want 2000000", got)
	}

	// Full scan sees both rows in key order.
	var keys []string
	err = tbl.ReadRows(ctx, bigtable.InfiniteRange(""), func(r bigtable.Row) bool {
		keys = append(keys, r.Key())
		return true
	})
	if err != nil {
		t.Fatalf("ReadRows scan: %v", err)
	}
	if len(keys) != 2 || keys[0] != "row1" || keys[1] != "row2" {
		t.Errorf("scan keys = %v, want [row1 row2]", keys)
	}
}

func TestBigtablePrefixAndChainFilterReads(t *testing.T) {
	data, admin := bigtableClients(t)
	mustTable(t, admin, "flt")
	tbl := data.Open("flt")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	for _, rk := range []string{"pre-a", "pre-b", "other-c"} {
		m := bigtable.NewMutation()
		m.Set("cf", "col1", 1_000_000, []byte("val1-"+rk))
		m.Set("cf", "col2", 2_000_000, []byte("val2-"+rk))
		if err := tbl.Apply(ctx, rk, m); err != nil {
			t.Fatalf("Apply %s: %v", rk, err)
		}
	}

	// Prefix range returns only the prefixed rows.
	var got []string
	err := tbl.ReadRows(ctx, bigtable.PrefixRange("pre-"), func(r bigtable.Row) bool {
		got = append(got, r.Key())
		return true
	})
	if err != nil {
		t.Fatalf("prefix read: %v", err)
	}
	if len(got) != 2 || got[0] != "pre-a" || got[1] != "pre-b" {
		t.Errorf("prefix rows = %v, want [pre-a pre-b]", got)
	}

	// Chain filter: family + qualifier regex + strip value. Values must be
	// stripped but timestamps preserved; only col2 cells survive.
	chain := bigtable.ChainFilters(
		bigtable.FamilyFilter("cf"),
		bigtable.ColumnFilter("col2"),
		bigtable.StripValueFilter(),
	)
	err = tbl.ReadRows(ctx, bigtable.InfiniteRange(""), func(r bigtable.Row) bool {
		fam := r["cf"]
		if len(fam) != 1 {
			t.Errorf("row %s: got %d cells after chain filter, want 1", r.Key(), len(fam))
			return true
		}
		if fam[0].Column != "cf:col2" {
			t.Errorf("row %s: column = %s, want cf:col2", r.Key(), fam[0].Column)
		}
		if len(fam[0].Value) != 0 {
			t.Errorf("row %s: stripped value = %q, want empty", r.Key(), fam[0].Value)
		}
		if fam[0].Timestamp != 2_000_000 {
			t.Errorf("row %s: timestamp = %d, want 2000000", r.Key(), fam[0].Timestamp)
		}
		return true
	}, bigtable.RowFilter(chain))
	if err != nil {
		t.Fatalf("chain filter read: %v", err)
	}
}

func TestBigtableSampleRowKeys(t *testing.T) {
	data, admin := bigtableClients(t)
	mustTable(t, admin, "smp")
	tbl := data.Open("smp")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	written := make([]string, 0, 20)
	for i := 0; i < 20; i++ {
		m := bigtable.NewMutation()
		m.Set("cf", "q", bigtable.ServerTime, []byte{byte('v')})
		rk := "srow-" + strings.Repeat("x", i) + string(rune('a'+i))
		written = append(written, rk)
		if err := tbl.Apply(ctx, rk, m); err != nil {
			t.Fatalf("Apply %s: %v", rk, err)
		}
	}
	keys, err := tbl.SampleRowKeys(ctx)
	if err != nil {
		t.Fatalf("SampleRowKeys: %v", err)
	}
	if len(keys) == 0 {
		t.Fatal("SampleRowKeys returned no keys")
	}
	for i := 1; i < len(keys); i++ {
		if keys[i] <= keys[i-1] {
			t.Errorf("sample not strictly increasing at %d: %q <= %q", i, keys[i], keys[i-1])
		}
	}
	if keys[len(keys)-1] != written[len(written)-1] {
		t.Errorf("last sample key = %q, want final row key %q", keys[len(keys)-1], written[len(written)-1])
	}
}

func TestBigtableCheckAndMutateRow(t *testing.T) {
	data, admin := bigtableClients(t)
	mustTable(t, admin, "cam")
	tbl := data.Open("cam")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Predicate false branch: row is empty, marker must NOT be set.
	mFalse := bigtable.NewMutation()
	mFalse.Set("cf", "marker", 1_000_000, []byte("false-branch"))
	mTrue := bigtable.NewMutation()
	mTrue.Set("cf", "marker", 1_000_000, []byte("true-branch"))
	cond := bigtable.ValueFilter("exists")
	var matched bool
	err := tbl.Apply(ctx, "camrow", bigtable.NewCondMutation(cond, mTrue, mFalse), bigtable.GetCondMutationResult(&matched))
	if err != nil {
		t.Fatalf("CheckAndMutateRow: %v", err)
	}
	if matched {
		t.Error("predicate matched on empty row, want false")
	}
	row, err := tbl.ReadRow(ctx, "camrow")
	if err != nil {
		t.Fatalf("ReadRow: %v", err)
	}
	if got := string(row["cf"][0].Value); got != "false-branch" {
		t.Errorf("false-branch value = %q, want false-branch", got)
	}

	// Predicate true branch: cf:marker now exists.
	mTrue2 := bigtable.NewMutation()
	mTrue2.Set("cf", "flag", 2_000_000, []byte("true-applied"))
	cond2 := bigtable.ValueFilter("false-branch")
	var matched2 bool
	err = tbl.Apply(ctx, "camrow", bigtable.NewCondMutation(cond2, mTrue2, nil), bigtable.GetCondMutationResult(&matched2))
	if err != nil {
		t.Fatalf("CheckAndMutateRow 2: %v", err)
	}
	matched = matched2
	if !matched {
		t.Error("predicate should have matched, want true")
	}
	row, err = tbl.ReadRow(ctx, "camrow")
	if err != nil {
		t.Fatalf("ReadRow 2: %v", err)
	}
	found := false
	for _, item := range row["cf"] {
		if item.Column == "cf:flag" && string(item.Value) == "true-applied" {
			found = true
		}
	}
	if !found {
		t.Errorf("true-branch mutation not applied: %v", row["cf"])
	}
}

func TestBigtableMutateRowsBatch(t *testing.T) {
	data, admin := bigtableClients(t)
	mustTable(t, admin, "batch")
	tbl := data.Open("batch")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	rowKeys := []string{"brow-1", "brow-2", "brow-3"}
	muts := make([]*bigtable.Mutation, len(rowKeys))
	for i, rk := range rowKeys {
		m := bigtable.NewMutation()
		m.Set("cf", "q", 1_000_000, []byte("val-"+rk))
		muts[i] = m
	}
	errs, err := tbl.ApplyBulk(ctx, rowKeys, muts)
	if err != nil {
		t.Fatalf("ApplyBulk: %v", err)
	}
	for i, e := range errs {
		if e != nil {
			t.Errorf("ApplyBulk entry %d: %v", i, e)
		}
	}
	for _, rk := range rowKeys {
		row, err := tbl.ReadRow(ctx, rk)
		if err != nil {
			t.Fatalf("ReadRow %s: %v", rk, err)
		}
		if got := string(row["cf"][0].Value); got != "val-"+rk {
			t.Errorf("row %s value = %q, want val-%s", rk, got, rk)
		}
	}
}

func TestBigtableDeleteMutations(t *testing.T) {
	data, admin := bigtableClients(t)
	mustTable(t, admin, "del")
	tbl := data.Open("del")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	m := bigtable.NewMutation()
	m.Set("cf", "keep", 1_000_000, []byte("k"))
	m.Set("cf", "drop", 1_000_000, []byte("d"))
	if err := tbl.Apply(ctx, "drow", m); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	del := bigtable.NewMutation()
	del.DeleteCellsInColumn("cf", "drop")
	if err := tbl.Apply(ctx, "drow", del); err != nil {
		t.Fatalf("Apply delete column: %v", err)
	}
	row, err := tbl.ReadRow(ctx, "drow")
	if err != nil {
		t.Fatalf("ReadRow: %v", err)
	}
	if len(row["cf"]) != 1 || row["cf"][0].Column != "cf:keep" {
		t.Errorf("after column delete: %v, want only cf:keep", row["cf"])
	}

	delFam := bigtable.NewMutation()
	delFam.DeleteCellsInFamily("cf")
	if err := tbl.Apply(ctx, "drow", delFam); err != nil {
		t.Fatalf("Apply delete family: %v", err)
	}
	row, err = tbl.ReadRow(ctx, "drow")
	if err != nil {
		t.Fatalf("ReadRow 2: %v", err)
	}
	if len(row) != 0 {
		t.Errorf("after family delete: %v, want empty row", row)
	}

	// DeleteFromRow via DeleteRow.
	delRow := bigtable.NewMutation()
	delRow.DeleteRow()
	if err := tbl.Apply(ctx, "drow", delRow); err != nil {
		t.Fatalf("Apply delete row: %v", err)
	}
	row, err = tbl.ReadRow(ctx, "drow")
	if err != nil {
		t.Fatalf("ReadRow 3: %v", err)
	}
	if len(row) != 0 {
		t.Errorf("after row delete: %v, want empty", row)
	}
}

func TestBigtableAdminLifecycle(t *testing.T) {
	_, admin := bigtableClients(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if err := admin.CreateTable(ctx, "life"); err != nil {
		t.Fatalf("CreateTable: %v", err)
	}
	if err := admin.CreateTable(ctx, "life"); status.Code(err) != codes.AlreadyExists {
		t.Errorf("recreate = %v, want AlreadyExists", err)
	}
	tables, err := admin.Tables(ctx)
	if err != nil {
		t.Fatalf("Tables: %v", err)
	}
	found := false
	for _, tbl := range tables {
		if tbl == "life" {
			found = true
		}
	}
	if !found {
		t.Errorf("Tables() = %v, want life listed", tables)
	}
	if err := admin.CreateColumnFamily(ctx, "life", "cf2"); err != nil {
		t.Fatalf("CreateColumnFamily: %v", err)
	}
	if err := admin.DeleteColumnFamily(ctx, "life", "cf2"); err != nil {
		t.Fatalf("DeleteColumnFamily: %v", err)
	}
	if err := admin.DeleteTable(ctx, "life"); err != nil {
		t.Fatalf("DeleteTable: %v", err)
	}
	tables, err = admin.Tables(ctx)
	if err != nil {
		t.Fatalf("Tables 2: %v", err)
	}
	for _, tbl := range tables {
		if tbl == "life" {
			t.Errorf("life still listed after delete: %v", tables)
		}
	}
}

func TestBigtableReadRowsLimitEndsCleanly(t *testing.T) {
	data, admin := bigtableClients(t)
	mustTable(t, admin, "lim")
	tbl := data.Open("lim")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	for _, rk := range []string{"lim-a", "lim-b", "lim-c", "lim-d"} {
		m := bigtable.NewMutation()
		m.Set("cf", "q", 1_000_000, []byte("v-"+rk))
		if err := tbl.Apply(ctx, rk, m); err != nil {
			t.Fatalf("Apply %s: %v", rk, err)
		}
	}

	// A limited scan that exhausts the limit mid-table must end the stream
	// cleanly (nil error) — ReadRow wraps every read in LimitRows(1).
	var got []string
	err := tbl.ReadRows(ctx, bigtable.InfiniteRange(""), func(r bigtable.Row) bool {
		got = append(got, r.Key())
		return true
	}, bigtable.LimitRows(2))
	if err != nil {
		t.Fatalf("limited ReadRows: %v", err)
	}
	if len(got) != 2 || got[0] != "lim-a" || got[1] != "lim-b" {
		t.Errorf("limited rows = %v, want [lim-a lim-b]", got)
	}

	// Same through ReadRow (LimitRows(1) under the hood) on a row that is
	// not the first in the table.
	row, err := tbl.ReadRow(ctx, "lim-d")
	if err != nil {
		t.Fatalf("ReadRow lim-d: %v", err)
	}
	if row.Key() != "lim-d" {
		t.Errorf("ReadRow key = %q, want lim-d", row.Key())
	}

	// Limit larger than the table also ends cleanly.
	var all []string
	err = tbl.ReadRows(ctx, bigtable.InfiniteRange(""), func(r bigtable.Row) bool {
		all = append(all, r.Key())
		return true
	}, bigtable.LimitRows(99))
	if err != nil {
		t.Fatalf("over-limit ReadRows: %v", err)
	}
	if len(all) != 4 {
		t.Errorf("over-limit rows = %v, want all 4", all)
	}
}

func TestBigtableReverseScan(t *testing.T) {
	data, admin := bigtableClients(t)
	mustTable(t, admin, "rev")
	tbl := data.Open("rev")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	for _, rk := range []string{"rev-a", "rev-b", "rev-c", "rev-d"} {
		m := bigtable.NewMutation()
		m.Set("cf", "q", 1_000_000, []byte("v-"+rk))
		if err := tbl.Apply(ctx, rk, m); err != nil {
			t.Fatalf("Apply %s: %v", rk, err)
		}
	}

	var got []string
	err := tbl.ReadRows(ctx, bigtable.InfiniteRange(""), func(r bigtable.Row) bool {
		got = append(got, r.Key())
		return true
	}, bigtable.ReverseScan())
	if err != nil {
		t.Fatalf("ReverseScan: %v", err)
	}
	if len(got) != 4 || got[0] != "rev-d" || got[1] != "rev-c" || got[2] != "rev-b" || got[3] != "rev-a" {
		t.Errorf("reverse rows = %v, want strictly descending", got)
	}

	// Reversed + row limit combined: first N rows in descending order.
	var limited []string
	err = tbl.ReadRows(ctx, bigtable.InfiniteRange(""), func(r bigtable.Row) bool {
		limited = append(limited, r.Key())
		return true
	}, bigtable.ReverseScan(), bigtable.LimitRows(2))
	if err != nil {
		t.Fatalf("reversed limited ReadRows: %v", err)
	}
	if len(limited) != 2 || limited[0] != "rev-d" || limited[1] != "rev-c" {
		t.Errorf("reversed limited rows = %v, want [rev-d rev-c]", limited)
	}
}

func TestBigtableReadRowsRowList(t *testing.T) {
	data, admin := bigtableClients(t)
	mustTable(t, admin, "rlist")
	tbl := data.Open("rlist")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	for _, rk := range []string{"a", "b", "c", "d"} {
		m := bigtable.NewMutation()
		m.Set("cf", "q", 1_000_000, []byte("v-"+rk))
		if err := tbl.Apply(ctx, rk, m); err != nil {
			t.Fatalf("Apply %s: %v", rk, err)
		}
	}

	// Explicit RowList including a missing key: only existing listed rows
	// are returned, in table (ascending) order.
	var got []string
	err := tbl.ReadRows(ctx, bigtable.RowList{"c", "missing", "a"}, func(r bigtable.Row) bool {
		got = append(got, r.Key())
		return true
	})
	if err != nil {
		t.Fatalf("RowList read: %v", err)
	}
	if len(got) != 2 || got[0] != "a" || got[1] != "c" {
		t.Errorf("RowList rows = %v, want [a c]", got)
	}
}

// ---- UpdateTable / deletion protection / consistency tokens (#334) ----

// rawAdminClient returns a low-level admin client pointed at the emulator,
// for cases the SDK does not expose (arbitrary update masks, consistency
// tokens). Call after bigtableClients (which sets BIGTABLE_EMULATOR_HOST).
func rawAdminClient(t *testing.T) btapb.BigtableTableAdminClient {
	t.Helper()
	host := os.Getenv("BIGTABLE_EMULATOR_HOST")
	if host == "" {
		t.Fatal("BIGTABLE_EMULATOR_HOST not set")
	}
	conn, err := grpc.NewClient(
		"passthrough:///"+host,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("dial raw admin client: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return btapb.NewBigtableTableAdminClient(conn)
}

func bigtableTableName(table string) string {
	return "projects/testproj/instances/testinst/tables/" + table
}

func TestBigtableUpdateTable(t *testing.T) {
	_, admin := bigtableClients(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	mustTable(t, admin, "upd")

	if err := admin.UpdateTableWithDeletionProtection(ctx, "upd", bigtable.Protected); err != nil {
		t.Fatalf("UpdateTableWithDeletionProtection(protected): %v", err)
	}
	ti, err := admin.TableInfo(ctx, "upd")
	if err != nil {
		t.Fatalf("TableInfo: %v", err)
	}
	if ti.DeletionProtection != bigtable.Protected {
		t.Errorf("deletion protection = %v, want Protected", ti.DeletionProtection)
	}

	if err := admin.UpdateTableWithDeletionProtection(ctx, "upd", bigtable.Unprotected); err != nil {
		t.Fatalf("UpdateTableWithDeletionProtection(unprotected): %v", err)
	}
	ti, err = admin.TableInfo(ctx, "upd")
	if err != nil {
		t.Fatalf("TableInfo: %v", err)
	}
	if ti.DeletionProtection != bigtable.Unprotected {
		t.Errorf("deletion protection = %v, want Unprotected", ti.DeletionProtection)
	}

	// change_stream_config
	if err := admin.UpdateTableWithChangeStream(ctx, "upd", time.Hour); err != nil {
		t.Fatalf("UpdateTableWithChangeStream: %v", err)
	}
	ti, err = admin.TableInfo(ctx, "upd")
	if err != nil {
		t.Fatalf("TableInfo: %v", err)
	}
	if ti.ChangeStreamRetention != time.Hour {
		t.Errorf("change stream retention = %v, want 1h", ti.ChangeStreamRetention)
	}

	// row_key_schema on a table with none (OK)
	schema := bigtable.StructType{
		Fields: []bigtable.StructField{{FieldName: "uid", FieldType: bigtable.BytesType{}}},
	}
	if err := admin.UpdateTableWithRowKeySchema(ctx, "upd", schema); err != nil {
		t.Fatalf("UpdateTableWithRowKeySchema: %v", err)
	}
	ti, err = admin.TableInfo(ctx, "upd")
	if err != nil {
		t.Fatalf("TableInfo: %v", err)
	}
	if ti.RowKeySchema == nil {
		t.Error("row key schema lost after update")
	}

	// unknown mask path → UNIMPLEMENTED (assert the status)
	raw := rawAdminClient(t)
	_, err = raw.UpdateTable(ctx, &btapb.UpdateTableRequest{
		Table:      &btapb.Table{Name: bigtableTableName("upd")},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"column_families"}},
	})
	if status.Code(err) != codes.Unimplemented {
		t.Errorf("column_families mask = %v, want UNIMPLEMENTED", err)
	}

	// missing table → NOT_FOUND
	err = admin.UpdateTableWithDeletionProtection(ctx, "missing", bigtable.Protected)
	if status.Code(err) != codes.NotFound {
		t.Errorf("missing table = %v, want NOT_FOUND", err)
	}

	// remove schema → INVALID_ARGUMENT without ignore_warnings
	_, err = raw.UpdateTable(ctx, &btapb.UpdateTableRequest{
		Table:      &btapb.Table{Name: bigtableTableName("upd")},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"row_key_schema"}},
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("remove schema without ignore_warnings = %v, want INVALID_ARGUMENT", err)
	}

	// remove schema with ignore_warnings (SDK helper sets it) → OK
	if err := admin.UpdateTableRemoveRowKeySchema(ctx, "upd"); err != nil {
		t.Fatalf("UpdateTableRemoveRowKeySchema: %v", err)
	}
	ti, err = admin.TableInfo(ctx, "upd")
	if err != nil {
		t.Fatalf("TableInfo: %v", err)
	}
	if ti.RowKeySchema != nil {
		t.Error("row key schema still set after removal")
	}
}

func TestBigtableDeletionProtection(t *testing.T) {
	_, admin := bigtableClients(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	mustTable(t, admin, "dp")

	if err := admin.UpdateTableWithDeletionProtection(ctx, "dp", bigtable.Protected); err != nil {
		t.Fatalf("protect: %v", err)
	}

	// DeleteTable → FAILED_PRECONDITION
	err := admin.DeleteTable(ctx, "dp")
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("delete = %v, want FAILED_PRECONDITION", err)
	}

	// family create still works with protection set
	if err := admin.CreateColumnFamily(ctx, "dp", "extra"); err != nil {
		t.Errorf("create column family under protection: %v", err)
	}

	// family drop → FAILED_PRECONDITION
	err = admin.DeleteColumnFamily(ctx, "dp", "cf")
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("drop = %v, want FAILED_PRECONDITION", err)
	}
}

func TestBigtableConsistencyToken(t *testing.T) {
	_, admin := bigtableClients(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	mustTable(t, admin, "tok")
	raw := rawAdminClient(t)
	name := bigtableTableName("tok")

	// empty token → INVALID_ARGUMENT
	_, err := raw.CheckConsistency(ctx, &btapb.CheckConsistencyRequest{Name: name})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("empty token = %v, want INVALID_ARGUMENT", err)
	}

	// missing table → NOT_FOUND
	_, err = raw.GenerateConsistencyToken(ctx, &btapb.GenerateConsistencyTokenRequest{
		Name: bigtableTableName("missing"),
	})
	if status.Code(err) != codes.NotFound {
		t.Errorf("generate on missing table = %v, want NOT_FOUND", err)
	}

	// generate on an existing table → non-empty token
	genResp, err := raw.GenerateConsistencyToken(ctx, &btapb.GenerateConsistencyTokenRequest{Name: name})
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	token := genResp.GetConsistencyToken()
	if token == "" {
		t.Fatal("empty consistency token")
	}

	// standard_read_remote_writes → Consistent=true
	std, err := raw.CheckConsistency(ctx, &btapb.CheckConsistencyRequest{
		Name:             name,
		ConsistencyToken: token,
		Mode: &btapb.CheckConsistencyRequest_StandardReadRemoteWrites{
			StandardReadRemoteWrites: &btapb.StandardReadRemoteWrites{},
		},
	})
	if err != nil {
		t.Fatalf("check standard: %v", err)
	}
	if !std.GetConsistent() {
		t.Error("standard mode: consistent = false, want true")
	}

	// data_boost_read_local_writes → Consistent=true
	boost, err := raw.CheckConsistency(ctx, &btapb.CheckConsistencyRequest{
		Name:             name,
		ConsistencyToken: token,
		Mode: &btapb.CheckConsistencyRequest_DataBoostReadLocalWrites{
			DataBoostReadLocalWrites: &btapb.DataBoostReadLocalWrites{},
		},
	})
	if err != nil {
		t.Fatalf("check data_boost: %v", err)
	}
	if !boost.GetConsistent() {
		t.Error("data_boost mode: consistent = false, want true")
	}

	// missing table → NOT_FOUND
	_, err = raw.CheckConsistency(ctx, &btapb.CheckConsistencyRequest{
		Name:             bigtableTableName("missing"),
		ConsistencyToken: token,
	})
	if status.Code(err) != codes.NotFound {
		t.Errorf("check on missing table = %v, want NOT_FOUND", err)
	}
}

// ---- backups / restore (blocked by #333 until it lands) ----

func TestBigtableBackups(t *testing.T) {
	data, admin := bigtableClients(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	mustTable(t, admin, "bkp")

	// write a row so the backup carries SizeBytes > 0
	m := bigtable.NewMutation()
	m.Set("cf", "q", 1_000_000, []byte("v"))
	if err := data.Open("bkp").Apply(ctx, "row1", m); err != nil {
		t.Fatalf("write row: %v", err)
	}

	if err := admin.CreateBackup(ctx, "bkp", "cluster1", "bkp1", time.Now().Add(48*time.Hour)); err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}
	info, err := admin.BackupInfo(ctx, "cluster1", "bkp1")
	if err != nil {
		t.Fatalf("BackupInfo: %v", err)
	}
	if info.State != "READY" {
		t.Errorf("backup state = %q, want READY", info.State)
	}
	if info.SizeBytes <= 0 {
		t.Errorf("backup size = %d, want > 0", info.SizeBytes)
	}
	if info.SourceTable != "bkp" {
		t.Errorf("backup source table = %q, want bkp", info.SourceTable)
	}

	// update expire_time — well-formed (in range)
	if err := admin.UpdateBackup(ctx, "cluster1", "bkp1", time.Now().Add(72*time.Hour)); err != nil {
		t.Errorf("UpdateBackup (well-formed): %v", err)
	}

	// out-of-range expire_time → INVALID_ARGUMENT
	err = admin.UpdateBackup(ctx, "cluster1", "bkp1", time.Now().Add(-time.Hour))
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("UpdateBackup (out of range) = %v, want INVALID_ARGUMENT", err)
	}

	// hot_to_standard_time on a STANDARD backup → FAILED_PRECONDITION
	err = admin.UpdateBackupHotToStandardTime(ctx, "cluster1", "bkp1", time.Now().Add(72*time.Hour))
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("UpdateBackupHotToStandardTime on standard = %v, want FAILED_PRECONDITION", err)
	}

	// CreateBackup of a STANDARD backup with HotToStandardTime → FAILED_PRECONDITION
	raw := rawAdminClient(t)
	_, err = raw.CreateBackup(ctx, &btapb.CreateBackupRequest{
		Parent:   "projects/testproj/instances/testinst/clusters/cluster1",
		BackupId: "bkp-standard-hts",
		Backup: &btapb.Backup{
			SourceTable:       bigtableTableName("bkp"),
			ExpireTime:        timestamppb.New(time.Now().Add(48 * time.Hour)),
			HotToStandardTime: timestamppb.New(time.Now().Add(72 * time.Hour)),
			BackupType:        btapb.Backup_STANDARD,
		},
	})
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("CreateBackup(STANDARD + hot_to_standard_time) = %v, want FAILED_PRECONDITION", err)
	}

	// CreateBackup of a HOT backup → success, GetBackup round-trips hot_to_standard_time
	hotTime := time.Now().Add(72 * time.Hour)
	if err := admin.CreateBackupWithOptions(ctx, "bkp", "cluster1", "bkp-hot",
		bigtable.WithExpiry(time.Now().Add(48*time.Hour)),
		bigtable.WithHotToStandardBackup(hotTime)); err != nil {
		t.Fatalf("CreateBackup(HOT + hot_to_standard_time): %v", err)
	}
	hotInfo, err := admin.BackupInfo(ctx, "cluster1", "bkp-hot")
	if err != nil {
		t.Fatalf("BackupInfo(HOT): %v", err)
	}
	if hotInfo.BackupType != bigtable.BackupTypeHot {
		t.Errorf("HOT backup type = %v, want Hot", hotInfo.BackupType)
	}
	if hotInfo.HotToStandardTime == nil {
		t.Fatal("HOT backup HotToStandardTime missing after round-trip")
	}
	if d := hotInfo.HotToStandardTime.UnixMicro() - hotTime.UnixMicro(); d < 0 || d > 60_000_000 {
		t.Errorf("HOT backup HotToStandardTime = %v, want ~%v (diff %d micros)", hotInfo.HotToStandardTime, hotTime, d)
	}

	// copy — success
	if err := admin.CopyBackup(ctx, "cluster1", "bkp1", "testproj", "testinst", "cluster2", "bkp2", time.Now().Add(48*time.Hour)); err != nil {
		t.Fatalf("CopyBackup: %v", err)
	}

	// taken dest id → ALREADY_EXISTS
	err = admin.CopyBackup(ctx, "cluster1", "bkp1", "testproj", "testinst", "cluster2", "bkp2", time.Now().Add(48*time.Hour))
	if status.Code(err) != codes.AlreadyExists {
		t.Errorf("CopyBackup to taken dest = %v, want ALREADY_EXISTS", err)
	}

	// copy of a copy → FAILED_PRECONDITION
	err = admin.CopyBackup(ctx, "cluster2", "bkp2", "testproj", "testinst", "cluster2", "bkp3", time.Now().Add(48*time.Hour))
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("CopyBackup of a copy = %v, want FAILED_PRECONDITION", err)
	}

	// expire_time outside 6h..30d → INVALID_ARGUMENT
	err = admin.CopyBackup(ctx, "cluster1", "bkp1", "testproj", "testinst", "cluster2", "bkp4", time.Now().Add(-time.Hour))
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("CopyBackup (out of range) = %v, want INVALID_ARGUMENT", err)
	}

	// source not found → NOT_FOUND
	err = admin.CopyBackup(ctx, "cluster1", "missing", "testproj", "testinst", "cluster2", "bkp5", time.Now().Add(48*time.Hour))
	if status.Code(err) != codes.NotFound {
		t.Errorf("CopyBackup (missing source) = %v, want NOT_FOUND", err)
	}

	// DeleteBackup — missing → NOT_FOUND
	err = admin.DeleteBackup(ctx, "cluster1", "missing")
	if status.Code(err) != codes.NotFound {
		t.Errorf("DeleteBackup (missing) = %v, want NOT_FOUND", err)
	}
}

func TestBigtableBackupsList(t *testing.T) {
	_, admin := bigtableClients(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	mustTable(t, admin, "bkpList")
	for _, id := range []string{"b1", "b2"} {
		if err := admin.CreateBackup(ctx, "bkpList", "cluster9", id, time.Now().Add(48*time.Hour)); err != nil {
			t.Fatalf("CreateBackup %s: %v", id, err)
		}
	}

	raw := rawAdminClient(t)
	parent := "projects/testproj/instances/testinst/clusters/cluster9"
	resp, err := raw.ListBackups(ctx, &btapb.ListBackupsRequest{Parent: parent, PageSize: 1})
	if err != nil {
		t.Fatalf("ListBackups: %v", err)
	}
	if len(resp.GetBackups()) != 1 {
		t.Errorf("page 1 = %d backups, want 1", len(resp.GetBackups()))
	}
	if resp.GetNextPageToken() == "" {
		t.Error("expected a next page token when results exceed the page")
	}

	resp2, err := raw.ListBackups(ctx, &btapb.ListBackupsRequest{Parent: parent, PageSize: 1, PageToken: resp.GetNextPageToken()})
	if err != nil {
		t.Fatalf("ListBackups (page 2): %v", err)
	}
	if len(resp2.GetBackups()) != 1 {
		t.Errorf("page 2 = %d backups, want 1", len(resp2.GetBackups()))
	}
	if resp2.GetBackups()[0].GetName() <= resp.GetBackups()[0].GetName() {
		t.Errorf("backups not ordered by name: %s then %s", resp.GetBackups()[0].GetName(), resp2.GetBackups()[0].GetName())
	}
}

func TestBigtableRestore(t *testing.T) {
	data, admin := bigtableClients(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	mustTable(t, admin, "restore")

	m := bigtable.NewMutation()
	m.Set("cf", "q", 1_000_000, []byte("v"))
	if err := data.Open("restore").Apply(ctx, "row1", m); err != nil {
		t.Fatalf("write row: %v", err)
	}
	if err := admin.CreateBackup(ctx, "restore", "cluster1", "bkp1", time.Now().Add(48*time.Hour)); err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}

	// restore — success, data preserved
	if err := admin.RestoreTable(ctx, "restored", "cluster1", "bkp1"); err != nil {
		t.Fatalf("RestoreTable: %v", err)
	}
	raw := rawAdminClient(t)
	tblResp, err := raw.GetTable(ctx, &btapb.GetTableRequest{Name: bigtableTableName("restored")})
	if err != nil {
		t.Fatalf("GetTable after restore: %v", err)
	}
	if tblResp.GetRestoreInfo() == nil {
		t.Error("restored table missing RestoreInfo")
	}
	row, err := data.Open("restored").ReadRow(ctx, "row1")
	if err != nil {
		t.Fatalf("ReadRow restored: %v", err)
	}
	if got := string(row["cf"][0].Value); got != "v" {
		t.Errorf("restored row value = %q, want v", got)
	}

	// target table exists → FAILED_PRECONDITION
	if err := admin.CreateTable(ctx, "restored-existing"); err != nil {
		t.Fatalf("CreateTable(restored-existing): %v", err)
	}
	err = admin.RestoreTable(ctx, "restored-existing", "cluster1", "bkp1")
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("restore into existing table = %v, want FAILED_PRECONDITION", err)
	}

	// source backup missing → NOT_FOUND
	err = admin.RestoreTable(ctx, "no-such", "cluster1", "missing")
	if status.Code(err) != codes.NotFound {
		t.Errorf("restore from missing backup = %v, want NOT_FOUND", err)
	}
}

func TestBigtableUpdateBackupExpireTimeBase(t *testing.T) {
	_, admin := bigtableClients(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	mustTable(t, admin, "bkp-base")

	raw := rawAdminClient(t)
	parent := "projects/testproj/instances/testinst/clusters/cluster-base"
	if _, err := raw.CreateBackup(ctx, &btapb.CreateBackupRequest{
		Parent:   parent,
		BackupId: "bkp-base",
		Backup: &btapb.Backup{
			SourceTable: bigtableTableName("bkp-base"),
			ExpireTime:  timestamppb.New(time.Now().Add(48 * time.Hour)),
		},
	}); err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}
	name := parent + "/backups/bkp-base"
	created, err := raw.GetBackup(ctx, &btapb.GetBackupRequest{Name: name})
	if err != nil {
		t.Fatalf("GetBackup: %v", err)
	}
	// Exactly 6h past the stored creation time must pass; the old code
	// rejected it because request time is a few micros past creation time.
	expire := timestamppb.New(created.GetStartTime().AsTime().Add(6 * time.Hour).UTC())
	if _, err := raw.UpdateBackup(ctx, &btapb.UpdateBackupRequest{
		Backup: &btapb.Backup{
			Name:       name,
			ExpireTime: expire,
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"expire_time"}},
	}); err != nil {
		t.Fatalf("UpdateBackup(expire_time == start_time+6h): %v", err)
	}
	after, err := raw.GetBackup(ctx, &btapb.GetBackupRequest{Name: name})
	if err != nil {
		t.Fatalf("GetBackup(after update): %v", err)
	}
	if got := after.GetExpireTime().AsTime(); !got.Equal(expire.AsTime()) {
		t.Errorf("expire_time = %v, want %v", got, expire.AsTime())
	}
}

// ---- table IAM (#302) ----

func TestBigtableIAM(t *testing.T) {
	_, admin := bigtableClients(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	mustTable(t, admin, "iam")
	raw := rawAdminClient(t)
	name := bigtableTableName("iam")

	// fresh table → version 1, no bindings, non-empty etag
	p, err := raw.GetIamPolicy(ctx, &iampb.GetIamPolicyRequest{Resource: name})
	if err != nil {
		t.Fatalf("GetIamPolicy (fresh): %v", err)
	}
	if p.GetVersion() != 1 {
		t.Errorf("version = %d, want 1", p.GetVersion())
	}
	if len(p.GetBindings()) != 0 {
		t.Errorf("fresh bindings = %v, want none", p.GetBindings())
	}
	if len(p.GetEtag()) == 0 {
		t.Error("fresh etag is empty")
	}

	// set a policy with one binding → returned policy carries it
	setResp, err := raw.SetIamPolicy(ctx, &iampb.SetIamPolicyRequest{
		Resource: name,
		Policy: &iampb.Policy{
			Version: 1,
			Bindings: []*iampb.Binding{
				{Role: "roles/bigtable.viewer", Members: []string{"user:alice@example.com"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("SetIamPolicy: %v", err)
	}
	if len(setResp.GetBindings()) != 1 || setResp.GetBindings()[0].GetRole() != "roles/bigtable.viewer" {
		t.Fatalf("SetIamPolicy returned %+v", setResp)
	}
	if len(setResp.GetEtag()) == 0 {
		t.Error("set etag is empty")
	}

	// follow-up get round-trips role, members and etag
	got, err := raw.GetIamPolicy(ctx, &iampb.GetIamPolicyRequest{Resource: name})
	if err != nil {
		t.Fatalf("GetIamPolicy (after set): %v", err)
	}
	if len(got.GetBindings()) != 1 {
		t.Fatalf("round-trip bindings = %v, want 1", got.GetBindings())
	}
	b := got.GetBindings()[0]
	if b.GetRole() != "roles/bigtable.viewer" {
		t.Errorf("role = %q, want roles/bigtable.viewer", b.GetRole())
	}
	if len(b.GetMembers()) != 1 || b.GetMembers()[0] != "user:alice@example.com" {
		t.Errorf("members = %v, want [user:alice@example.com]", b.GetMembers())
	}
	if string(got.GetEtag()) != string(setResp.GetEtag()) {
		t.Errorf("etag changed between set and get: %q vs %q", setResp.GetEtag(), got.GetEtag())
	}

	// a binding with a condition round-trips the expression
	condExpr := `request.resource.name.startsWith("projects/")`
	_, err = raw.SetIamPolicy(ctx, &iampb.SetIamPolicyRequest{
		Resource: name,
		Policy: &iampb.Policy{
			Version: 1,
			Bindings: []*iampb.Binding{
				{
					Role:      "roles/bigtable.reader",
					Members:   []string{"user:bob@example.com"},
					Condition: &expr.Expr{Expression: condExpr},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("SetIamPolicy (condition): %v", err)
	}
	got2, err := raw.GetIamPolicy(ctx, &iampb.GetIamPolicyRequest{Resource: name})
	if err != nil {
		t.Fatalf("GetIamPolicy (after condition set): %v", err)
	}
	if len(got2.GetBindings()) != 1 {
		t.Fatalf("condition round-trip bindings = %v, want 1", got2.GetBindings())
	}
	c := got2.GetBindings()[0].GetCondition()
	if c == nil {
		t.Fatal("condition lost in round-trip")
	}
	if c.GetExpression() != condExpr {
		t.Errorf("condition expression = %q, want %q", c.GetExpression(), condExpr)
	}

	// testIamPermissions echoes exactly the requested permissions
	resp, err := raw.TestIamPermissions(ctx, &iampb.TestIamPermissionsRequest{
		Resource:    name,
		Permissions: []string{"bigtable.tables.get", "bigtable.tables.list"},
	})
	if err != nil {
		t.Fatalf("TestIamPermissions: %v", err)
	}
	if len(resp.GetPermissions()) != 2 ||
		resp.GetPermissions()[0] != "bigtable.tables.get" ||
		resp.GetPermissions()[1] != "bigtable.tables.list" {
		t.Errorf("permissions = %v, want [bigtable.tables.get bigtable.tables.list]", resp.GetPermissions())
	}

	// missing table → NOT_FOUND on all three methods
	missing := bigtableTableName("iam-missing")
	if _, err = raw.GetIamPolicy(ctx, &iampb.GetIamPolicyRequest{Resource: missing}); status.Code(err) != codes.NotFound {
		t.Errorf("GetIamPolicy (missing table) = %v, want NOT_FOUND", err)
	}
	if _, err = raw.SetIamPolicy(ctx, &iampb.SetIamPolicyRequest{Resource: missing, Policy: &iampb.Policy{Version: 1}}); status.Code(err) != codes.NotFound {
		t.Errorf("SetIamPolicy (missing table) = %v, want NOT_FOUND", err)
	}
	if _, err = raw.TestIamPermissions(ctx, &iampb.TestIamPermissionsRequest{Resource: missing}); status.Code(err) != codes.NotFound {
		t.Errorf("TestIamPermissions (missing table) = %v, want NOT_FOUND", err)
	}

	// missing backup → NOT_FOUND
	missingBackup := "projects/testproj/instances/testinst/clusters/cluster1/backups/missing"
	if _, err = raw.GetIamPolicy(ctx, &iampb.GetIamPolicyRequest{Resource: missingBackup}); status.Code(err) != codes.NotFound {
		t.Errorf("GetIamPolicy (missing backup) = %v, want NOT_FOUND", err)
	}
}

func TestBigtableIAMBackup(t *testing.T) {
	_, admin := bigtableClients(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	mustTable(t, admin, "iambak")
	if err := admin.CreateBackup(ctx, "iambak", "cluster1", "iam-bak", time.Now().Add(48*time.Hour)); err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}
	raw := rawAdminClient(t)
	name := "projects/testproj/instances/testinst/clusters/cluster1/backups/iam-bak"

	// fresh backup → version 1, no bindings, etag non-empty
	p, err := raw.GetIamPolicy(ctx, &iampb.GetIamPolicyRequest{Resource: name})
	if err != nil {
		t.Fatalf("GetIamPolicy (fresh backup): %v", err)
	}
	if p.GetVersion() != 1 {
		t.Errorf("version = %d, want 1", p.GetVersion())
	}
	if len(p.GetBindings()) != 0 {
		t.Errorf("fresh backup bindings = %v, want none", p.GetBindings())
	}
	if len(p.GetEtag()) == 0 {
		t.Error("fresh backup etag is empty")
	}

	// set → get round-trips
	if _, err = raw.SetIamPolicy(ctx, &iampb.SetIamPolicyRequest{
		Resource: name,
		Policy: &iampb.Policy{
			Version: 1,
			Bindings: []*iampb.Binding{
				{Role: "roles/bigtable.admin", Members: []string{"user:carol@example.com"}},
			},
		},
	}); err != nil {
		t.Fatalf("SetIamPolicy (backup): %v", err)
	}
	got, err := raw.GetIamPolicy(ctx, &iampb.GetIamPolicyRequest{Resource: name})
	if err != nil {
		t.Fatalf("GetIamPolicy (backup): %v", err)
	}
	if len(got.GetBindings()) != 1 || got.GetBindings()[0].GetRole() != "roles/bigtable.admin" {
		t.Fatalf("backup round-trip = %+v", got)
	}

	// testIamPermissions echoes exactly
	resp, err := raw.TestIamPermissions(ctx, &iampb.TestIamPermissionsRequest{
		Resource:    name,
		Permissions: []string{"bigtable.backups.get"},
	})
	if err != nil {
		t.Fatalf("TestIamPermissions (backup): %v", err)
	}
	if len(resp.GetPermissions()) != 1 || resp.GetPermissions()[0] != "bigtable.backups.get" {
		t.Errorf("permissions = %v, want [bigtable.backups.get]", resp.GetPermissions())
	}
}

func TestBigtableIAMPolicyDeletedWithTable(t *testing.T) {
	_, admin := bigtableClients(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	mustTable(t, admin, "iamdel")
	raw := rawAdminClient(t)
	name := bigtableTableName("iamdel")

	if _, err := raw.SetIamPolicy(ctx, &iampb.SetIamPolicyRequest{
		Resource: name,
		Policy: &iampb.Policy{
			Version: 1,
			Bindings: []*iampb.Binding{
				{Role: "roles/bigtable.viewer", Members: []string{"user:alice@example.com"}},
			},
		},
	}); err != nil {
		t.Fatalf("SetIamPolicy: %v", err)
	}

	if err := admin.DeleteTable(ctx, "iamdel"); err != nil {
		t.Fatalf("DeleteTable: %v", err)
	}
	if err := admin.CreateTable(ctx, "iamdel"); err != nil {
		t.Fatalf("CreateTable (recreate): %v", err)
	}

	p, err := raw.GetIamPolicy(ctx, &iampb.GetIamPolicyRequest{Resource: name})
	if err != nil {
		t.Fatalf("GetIamPolicy (after delete + recreate): %v", err)
	}
	if len(p.GetBindings()) != 0 {
		t.Errorf("bindings after delete + recreate = %v, want none", p.GetBindings())
	}
	if p.GetVersion() != 1 {
		t.Errorf("version after delete + recreate = %d, want 1", p.GetVersion())
	}
}

func TestBigtableReadModifyWrite(t *testing.T) {
	data, admin := bigtableClients(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// PingAndWarm succeeds; the connection-priming RPC must not fail.
	if err := data.PingAndWarm(ctx); err != nil {
		t.Fatalf("PingAndWarm: %v", err)
	}

	mustTable(t, admin, "rmw")
	tbl := data.Open("rmw")

	// Increment on an unset cell: 0 -> 5, then 5 -> 8.
	m := bigtable.NewReadModifyWrite()
	m.Increment("cf", "counter", 5)
	written, err := tbl.ApplyReadModifyWrite(ctx, "rmw-inc", m)
	if err != nil {
		t.Fatalf("Increment 0->5: %v", err)
	}
	// The response carries exactly the newly written cell per touched column.
	if len(written["cf"]) != 1 {
		t.Fatalf("0->5 response: cells = %d, want 1", len(written["cf"]))
	}
	if got := binary.BigEndian.Uint64(written["cf"][0].Value); got != 5 {
		t.Errorf("0->5 response: counter = %d, want 5", got)
	}
	row, err := tbl.ReadRow(ctx, "rmw-inc")
	if err != nil {
		t.Fatalf("ReadRow 0->5: %v", err)
	}
	if len(row["cf"]) != 1 {
		t.Fatalf("after 0->5: cells = %d, want 1", len(row["cf"]))
	}
	if got := binary.BigEndian.Uint64(row["cf"][0].Value); got != 5 {
		t.Errorf("after 0->5: counter = %d, want 5", got)
	}

	m = bigtable.NewReadModifyWrite()
	m.Increment("cf", "counter", 3)
	written, err = tbl.ApplyReadModifyWrite(ctx, "rmw-inc", m)
	if err != nil {
		t.Fatalf("Increment 5->8: %v", err)
	}
	if len(written["cf"]) != 1 {
		t.Fatalf("5->8 response: cells = %d, want 1", len(written["cf"]))
	}
	if got := binary.BigEndian.Uint64(written["cf"][0].Value); got != 8 {
		t.Errorf("5->8 response: counter = %d, want 8", got)
	}
	// The row may keep the earlier cell (timestamps differ across the
	// millisecond boundary); the newest cell always carries the new bytes.
	row, err = tbl.ReadRow(ctx, "rmw-inc")
	if err != nil {
		t.Fatalf("ReadRow 5->8: %v", err)
	}
	if len(row["cf"]) == 0 {
		t.Fatal("after 5->8: row has no cells")
	}
	if got := binary.BigEndian.Uint64(row["cf"][0].Value); got != 8 {
		t.Errorf("after 5->8: counter = %d, want 8", got)
	}

	// Append on an unset cell: "" -> "abc", then "abc" -> "abcdef".
	m = bigtable.NewReadModifyWrite()
	m.AppendValue("cf", "payload", []byte("abc"))
	written, err = tbl.ApplyReadModifyWrite(ctx, "rmw-append", m)
	if err != nil {
		t.Fatalf("Append 0->abc: %v", err)
	}
	if len(written["cf"]) != 1 {
		t.Fatalf("abc response: cells = %d, want 1", len(written["cf"]))
	}
	if got := string(written["cf"][0].Value); got != "abc" {
		t.Errorf("abc response: payload = %q, want abc", got)
	}
	row, err = tbl.ReadRow(ctx, "rmw-append")
	if err != nil {
		t.Fatalf("ReadRow abc: %v", err)
	}
	if len(row["cf"]) != 1 {
		t.Fatalf("after abc: cells = %d, want 1", len(row["cf"]))
	}
	if got := string(row["cf"][0].Value); got != "abc" {
		t.Errorf("after abc: payload = %q, want abc", got)
	}

	m = bigtable.NewReadModifyWrite()
	m.AppendValue("cf", "payload", []byte("def"))
	written, err = tbl.ApplyReadModifyWrite(ctx, "rmw-append", m)
	if err != nil {
		t.Fatalf("Append abc->abcdef: %v", err)
	}
	if len(written["cf"]) != 1 {
		t.Fatalf("abcdef response: cells = %d, want 1", len(written["cf"]))
	}
	if got := string(written["cf"][0].Value); got != "abcdef" {
		t.Errorf("abcdef response: payload = %q, want abcdef", got)
	}
	row, err = tbl.ReadRow(ctx, "rmw-append")
	if err != nil {
		t.Fatalf("ReadRow abcdef: %v", err)
	}
	if len(row["cf"]) == 0 {
		t.Fatal("after abcdef: row has no cells")
	}
	if got := string(row["cf"][0].Value); got != "abcdef" {
		t.Errorf("after abcdef: payload = %q, want abcdef", got)
	}

	// ReadModifyWriteRow against an unknown table → NotFound.
	m = bigtable.NewReadModifyWrite()
	m.Increment("cf", "counter", 1)
	_, err = data.Open("rmw-missing").ApplyReadModifyWrite(ctx, "row", m)
	if status.Code(err) != codes.NotFound {
		t.Errorf("unknown table = %v, want NotFound", err)
	}

	// Increment on a non-8-byte cell → InvalidArgument, nothing written.
	m = bigtable.NewReadModifyWrite()
	m.AppendValue("cf", "bad", []byte("abc"))
	_, err = tbl.ApplyReadModifyWrite(ctx, "rmw-bad", m)
	if err != nil {
		t.Fatalf("setup (append abc): %v", err)
	}
	m = bigtable.NewReadModifyWrite()
	m.Increment("cf", "bad", 1)
	_, err = tbl.ApplyReadModifyWrite(ctx, "rmw-bad", m)
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("increment on non-8-byte cell = %v, want InvalidArgument", err)
	}
	row, err = tbl.ReadRow(ctx, "rmw-bad")
	if err != nil {
		t.Fatalf("ReadRow after failed increment: %v", err)
	}
	if len(row["cf"]) != 1 {
		t.Fatalf("after failed increment: cells = %d, want 1 (unchanged)", len(row["cf"]))
	}
	if got := string(row["cf"][0].Value); got != "abc" {
		t.Errorf("after failed increment: bad = %q, want abc (unchanged)", got)
	}
}
