package gcplocaltest

import (
	"context"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	firestorepb "cloud.google.com/go/firestore/apiv1/firestorepb"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

func newFirestore(t *testing.T, em *testutil.Emulator) *firestore.Client {
	t.Helper()
	t.Setenv("FIRESTORE_EMULATOR_HOST", em.Host)
	conn, err := grpc.NewClient(em.Host, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	client, err := firestore.NewClient(context.Background(), project,
		option.WithGRPCConn(conn),
		option.WithoutAuthentication(),
	)
	if err != nil {
		t.Fatalf("firestore client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestFirestoreSetGetUpdateDelete(t *testing.T) {
	em := testutil.Start(t)
	client := newFirestore(t, em)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	doc := client.Collection("users").Doc("alice")
	_, err := doc.Set(ctx, map[string]any{
		"name":  "Alice",
		"age":   30,
		"score": 99.5,
	})
	if err != nil {
		t.Fatalf("set: %v", err)
	}

	snap, err := doc.Get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	data := snap.Data()
	if data["name"] != "Alice" {
		t.Errorf("name = %v", data["name"])
	}
	if data["age"] != int64(30) {
		t.Errorf("age = %v (%T)", data["age"], data["age"])
	}

	_, err = doc.Update(ctx, []firestore.Update{{Path: "age", Value: 31}})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	snap, _ = doc.Get(ctx)
	if snap.Data()["age"] != int64(31) {
		t.Errorf("age after update = %v", snap.Data()["age"])
	}

	if _, err := doc.Delete(ctx); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := doc.Get(ctx); err == nil {
		t.Error("expected error reading deleted doc")
	}
}

func TestFirestoreCollectionQuery(t *testing.T) {
	em := testutil.Start(t)
	client := newFirestore(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	coll := client.Collection("items")
	if _, err := coll.Doc("a").Set(ctx, map[string]any{"v": 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := coll.Doc("b").Set(ctx, map[string]any{"v": 2}); err != nil {
		t.Fatal(err)
	}

	docs, err := coll.Documents(ctx).GetAll()
	if err != nil {
		t.Fatalf("getall: %v", err)
	}
	if len(docs) != 2 {
		t.Errorf("expected 2 docs, got %d", len(docs))
	}
}

func seedCities(t *testing.T, client *firestore.Client, ctx context.Context) {
	t.Helper()
	cities := client.Collection("cities")
	seed := []struct {
		id  string
		pop int64
	}{
		{"aaa", 100},
		{"bbb", 250},
		{"ccc", 500},
		{"ddd", 1000},
	}
	for _, s := range seed {
		if _, err := cities.Doc(s.id).Set(ctx, map[string]any{"population": s.pop}); err != nil {
			t.Fatalf("seed %s: %v", s.id, err)
		}
	}
}

func seedLandmarks(t *testing.T, client *firestore.Client, ctx context.Context) {
	t.Helper()
	landmarks := client.Collection("countries").Doc("france").Collection("landmarks")
	for i, id := range []string{"l1", "l2", "l3", "l4", "l5", "l6"} {
		if _, err := landmarks.Doc(id).Set(ctx, map[string]any{"rank": 1.5 + 1.0*float64(i)}); err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
}

func TestFirestoreAggregationQueries(t *testing.T) {
	em := testutil.Start(t)
	client := newFirestore(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	seedCities(t, client, ctx)

	result, err := client.Collection("cities").NewAggregationQuery().
		WithCount("total").
		WithSum("population", "total_pop").
		WithAvg("population", "avg_pop").
		Get(ctx)
	if err != nil {
		t.Fatalf("aggregation: %v", err)
	}

	totalVal, ok := result["total"].(*firestorepb.Value)
	if !ok {
		t.Fatalf("total type = %T", result["total"])
	}
	if got := totalVal.GetIntegerValue(); got != 4 {
		t.Errorf("count = %d, want 4", got)
	}
	sumVal, ok := result["total_pop"].(*firestorepb.Value)
	if !ok {
		t.Fatalf("total_pop type = %T", result["total_pop"])
	}
	if got := sumVal.GetIntegerValue(); got != 1850 {
		t.Errorf("sum = %d, want 1850", got)
	}
	avgVal, ok := result["avg_pop"].(*firestorepb.Value)
	if !ok {
		t.Fatalf("avg_pop type = %T", result["avg_pop"])
	}
	if got := avgVal.GetDoubleValue(); got != 462.5 {
		t.Errorf("avg = %v, want 462.5", got)
	}
}

func TestFirestoreFilteredAggregationQueries(t *testing.T) {
	em := testutil.Start(t)
	client := newFirestore(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	seedCities(t, client, ctx)

	result, err := client.Collection("cities").Where("population", ">", 200).
		NewAggregationQuery().
		WithCount("total").
		WithSum("population", "total_pop").
		WithAvg("population", "avg_pop").
		Get(ctx)
	if err != nil {
		t.Fatalf("filtered aggregation: %v", err)
	}

	totalVal, ok := result["total"].(*firestorepb.Value)
	if !ok {
		t.Fatalf("total type = %T", result["total"])
	}
	if got := totalVal.GetIntegerValue(); got != 3 {
		t.Errorf("count = %d, want 3", got)
	}
	sumVal, ok := result["total_pop"].(*firestorepb.Value)
	if !ok {
		t.Fatalf("total_pop type = %T", result["total_pop"])
	}
	if got := sumVal.GetIntegerValue(); got != 1750 {
		t.Errorf("sum = %d, want 1750", got)
	}
	avgVal, ok := result["avg_pop"].(*firestorepb.Value)
	if !ok {
		t.Fatalf("avg_pop type = %T", result["avg_pop"])
	}
	if got := avgVal.GetDoubleValue(); got != 1750.0/3 {
		t.Errorf("avg = %v, want %v", got, 1750.0/3)
	}
}

func TestFirestoreListCollectionIds(t *testing.T) {
	em := testutil.Start(t)
	client := newFirestore(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := client.Collection("cities").Doc("aaa").Set(ctx, map[string]any{"population": int64(1)}); err != nil {
		t.Fatalf("seed cities: %v", err)
	}
	if _, err := client.Collection("countries").Doc("france").Set(ctx, map[string]any{"code": "FR"}); err != nil {
		t.Fatalf("seed countries: %v", err)
	}
	if _, err := client.Collection("countries").Doc("france").Collection("landmarks").Doc("l1").Set(ctx, map[string]any{"rank": 1.5}); err != nil {
		t.Fatalf("seed landmarks: %v", err)
	}

	rootIter := client.Collections(ctx)
	ids := []string{}
	for {
		ref, err := rootIter.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			t.Fatalf("root collections: %v", err)
		}
		ids = append(ids, ref.ID)
	}
	if len(ids) != 2 || ids[0] != "cities" || ids[1] != "countries" {
		t.Errorf("root collections = %v, want [cities countries]", ids)
	}

	docIter := client.Collection("countries").Doc("france").Collections(ctx)
	docIDs := []string{}
	for {
		ref, err := docIter.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			t.Fatalf("doc collections: %v", err)
		}
		docIDs = append(docIDs, ref.ID)
	}
	if len(docIDs) != 1 || docIDs[0] != "landmarks" {
		t.Errorf("doc collections = %v, want [landmarks]", docIDs)
	}
}

func TestFirestorePartitionQuery(t *testing.T) {
	em := testutil.Start(t)
	client := newFirestore(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	seedLandmarks(t, client, ctx)

	partitions, err := client.CollectionGroup("landmarks").GetPartitionedQueries(ctx, 4)
	if err != nil {
		t.Fatalf("GetPartitionedQueries: %v", err)
	}
	if len(partitions) < 1 {
		t.Fatal("expected at least one partition")
	}

	seen := map[string]bool{}
	total := 0
	for _, q := range partitions {
		docs, err := q.Documents(ctx).GetAll()
		if err != nil {
			t.Fatalf("partition query: %v", err)
		}
		for _, d := range docs {
			if seen[d.Ref.ID] {
				t.Errorf("doc %s appears in more than one partition", d.Ref.ID)
			}
			seen[d.Ref.ID] = true
			total++
		}
	}
	if total != 6 {
		t.Errorf("partitions cover %d docs, want 6", total)
	}
	for _, id := range []string{"l1", "l2", "l3", "l4", "l5", "l6"} {
		if !seen[id] {
			t.Errorf("missing doc %s in partitions", id)
		}
	}
}

func TestFirestoreRunQueryAllDescendantsAndCursors(t *testing.T) {
	em := testutil.Start(t)
	client := newFirestore(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	seedCities(t, client, ctx)
	seedLandmarks(t, client, ctx)

	all, err := client.CollectionGroup("landmarks").
		OrderBy(firestore.DocumentID, firestore.Asc).
		Documents(ctx).
		GetAll()
	if err != nil {
		t.Fatalf("collection-group query: %v", err)
	}
	if len(all) != 6 {
		t.Errorf("collection-group query: got %d docs, want 6", len(all))
	}
	wantIDs := []string{"l1", "l2", "l3", "l4", "l5", "l6"}
	for i, d := range all {
		if i >= len(wantIDs) {
			break
		}
		if d.Ref.ID != wantIDs[i] {
			t.Errorf("doc %d = %s, want %s", i, d.Ref.ID, wantIDs[i])
		}
	}

	cursorDocs, err := client.Collection("cities").
		OrderBy(firestore.DocumentID, firestore.Asc).
		StartAt("bbb").
		EndAt("ccc").
		Documents(ctx).
		GetAll()
	if err != nil {
		t.Fatalf("cursor query: %v", err)
	}
	gotIDs := []string{}
	for _, d := range cursorDocs {
		gotIDs = append(gotIDs, d.Ref.ID)
	}
	if len(gotIDs) != 2 || gotIDs[0] != "bbb" || gotIDs[1] != "ccc" {
		t.Errorf("cursor query ids = %v, want [bbb ccc]", gotIDs)
	}
}

func TestFirestoreAggregationSumMixedTypes(t *testing.T) {
	em := testutil.Start(t)
	client := newFirestore(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	coll := client.Collection("mixed_sum")
	if _, err := coll.Doc("a").Set(ctx, map[string]any{"population": int64(100)}); err != nil {
		t.Fatalf("seed a: %v", err)
	}
	if _, err := coll.Doc("b").Set(ctx, map[string]any{"population": 2.5}); err != nil {
		t.Fatalf("seed b: %v", err)
	}

	result, err := client.Collection("mixed_sum").NewAggregationQuery().
		WithSum("population", "total").
		Get(ctx)
	if err != nil {
		t.Fatalf("aggregation: %v", err)
	}

	totalVal, ok := result["total"].(*firestorepb.Value)
	if !ok {
		t.Fatalf("total type = %T", result["total"])
	}
	if _, ok := totalVal.GetValueType().(*firestorepb.Value_DoubleValue); !ok {
		t.Fatalf("total value type = %T, want double", totalVal.GetValueType())
	}
	if got := totalVal.GetDoubleValue(); got != 102.5 {
		t.Errorf("sum = %v, want 102.5", got)
	}
}

func TestFirestoreWhereSelectRejected(t *testing.T) {
	em := testutil.Start(t)
	client := newFirestore(t, em)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	seedCities(t, client, ctx)

	_, err := client.Collection("cities").Where("population", ">", 100).Documents(ctx).GetAll()
	if err == nil {
		t.Fatal("expected error for where filter, got nil")
	}
	if code := status.Code(err); code != codes.InvalidArgument {
		t.Errorf("where error code = %v, want %v", code, codes.InvalidArgument)
	}

	_, err = client.Collection("cities").Select("population").Documents(ctx).GetAll()
	if err == nil {
		t.Fatal("expected error for select projection, got nil")
	}
	if code := status.Code(err); code != codes.InvalidArgument {
		t.Errorf("select error code = %v, want %v", code, codes.InvalidArgument)
	}
}
