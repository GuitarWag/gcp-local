package gcplocaltest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"cloud.google.com/go/pubsub"
	pb "cloud.google.com/go/pubsub/apiv1/pubsubpb"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

const testAvroDefinition = `{"type":"record","name":"GeoPoint","fields":[{"name":"latitude","type":"double"}]}`

func newSchemaTestClient(t *testing.T, em *testutil.Emulator) *pubsub.SchemaClient {
	t.Helper()
	t.Setenv("PUBSUB_EMULATOR_HOST", em.Host)
	t.Setenv("PUBSUB_PROJECT_ID", project)
	conn, err := grpc.NewClient(em.Host, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	client, err := pubsub.NewSchemaClient(context.Background(), project,
		option.WithGRPCConn(conn),
		option.WithoutAuthentication(),
	)
	if err != nil {
		t.Fatalf("schema client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func expectCode(t *testing.T, err error, want codes.Code, msg string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected error %s, got nil", msg, want)
	}
	if got := status.Code(err); got != want {
		t.Fatalf("%s: expected %s, got %s (%v)", msg, want, got, err)
	}
}

func listAllSchemas(t *testing.T, client *pubsub.SchemaClient, ctx context.Context, view pubsub.SchemaView) []*pubsub.SchemaConfig {
	t.Helper()
	iter := client.Schemas(ctx, view)
	out := make([]*pubsub.SchemaConfig, 0)
	for {
		s, err := iter.Next()
		if errors.Is(err, iterator.Done) {
			return out
		}
		if err != nil {
			t.Fatalf("list schemas: %v", err)
		}
		out = append(out, s)
	}
}

func listRevisions(t *testing.T, client *pubsub.SchemaClient, ctx context.Context, schemaID string, view pubsub.SchemaView) []*pubsub.SchemaConfig {
	t.Helper()
	iter := client.ListSchemaRevisions(ctx, schemaID, view)
	out := make([]*pubsub.SchemaConfig, 0)
	for {
		s, err := iter.Next()
		if errors.Is(err, iterator.Done) {
			return out
		}
		if err != nil {
			t.Fatalf("list schema revisions: %v", err)
		}
		out = append(out, s)
	}
}

// TestSchemasGRPCLifecycle covers create/get/list/commit/rollback/list-revisions/
// delete-revision/delete against the emulator.
func TestSchemasGRPCLifecycle(t *testing.T) {
	em := testutil.Start(t)
	client := newSchemaTestClient(t, em)
	ctx := context.Background()

	name := "projects/" + project + "/schemas/go-lifecycle"
	created, err := client.CreateSchema(ctx, "go-lifecycle", pubsub.SchemaConfig{
		Type:       pubsub.SchemaAvro,
		Definition: testAvroDefinition,
	})
	if err != nil {
		t.Fatalf("create schema: %v", err)
	}
	if created.Name != name {
		t.Errorf("created.Name = %q, want %q", created.Name, name)
	}
	if created.Type != pubsub.SchemaAvro {
		t.Errorf("created.Type = %v, want %v", created.Type, pubsub.SchemaAvro)
	}
	if created.Definition != testAvroDefinition {
		t.Errorf("created.Definition = %q, want %q", created.Definition, testAvroDefinition)
	}
	if created.RevisionID == "" {
		t.Error("created.RevisionID is empty")
	}
	originalRevision := created.RevisionID

	// duplicate create must fail AlreadyExists
	_, err = client.CreateSchema(ctx, "go-lifecycle", pubsub.SchemaConfig{
		Type:       pubsub.SchemaAvro,
		Definition: testAvroDefinition,
	})
	expectCode(t, err, codes.AlreadyExists, "duplicate create")

	// get: unset view defaults to FULL (definition present)
	full, err := client.Schema(ctx, "go-lifecycle", pubsub.SchemaViewUnspecified)
	if err != nil {
		t.Fatalf("get schema: %v", err)
	}
	if full.Definition != testAvroDefinition {
		t.Errorf("full get definition = %q, want %q", full.Definition, testAvroDefinition)
	}
	if full.RevisionID != originalRevision {
		t.Errorf("full get revisionId = %q, want %q", full.RevisionID, originalRevision)
	}

	// get with BASIC view: definition omitted
	basic, err := client.Schema(ctx, "go-lifecycle", pubsub.SchemaViewBasic)
	if err != nil {
		t.Fatalf("get schema BASIC: %v", err)
	}
	if basic.Definition != "" {
		t.Errorf("BASIC get definition = %q, want empty", basic.Definition)
	}

	// list: unset view defaults to BASIC (definition omitted)
	all := listAllSchemas(t, client, ctx, pubsub.SchemaViewUnspecified)
	found := false
	for _, s := range all {
		if s.Name == name {
			found = true
			if s.Definition != "" {
				t.Errorf("list entry definition = %q, want empty", s.Definition)
			}
			if s.RevisionID != originalRevision {
				t.Errorf("list entry revisionId = %q, want %q", s.RevisionID, originalRevision)
			}
		}
	}
	if !found {
		t.Fatalf("schema %q not in list", name)
	}

	// commit a new revision; it becomes head
	committed, err := client.CommitSchema(ctx, "go-lifecycle", pubsub.SchemaConfig{
		Type:       pubsub.SchemaProtocolBuffer,
		Definition: "syntax = \"proto3\"; message Point { double lat = 1; }",
	})
	if err != nil {
		t.Fatalf("commit schema: %v", err)
	}
	if committed.RevisionID == "" || committed.RevisionID == originalRevision {
		t.Fatalf("committed revisionId = %q, want a fresh id (old %q)", committed.RevisionID, originalRevision)
	}
	if committed.Type != pubsub.SchemaProtocolBuffer {
		t.Errorf("committed.Type = %v, want %v", committed.Type, pubsub.SchemaProtocolBuffer)
	}
	if committed.Definition == "" {
		t.Error("committed.Definition is empty")
	}

	// listRevisions newest first: head revision is the one just committed
	revs := listRevisions(t, client, ctx, "go-lifecycle", pubsub.SchemaViewUnspecified)
	if len(revs) != 2 {
		t.Fatalf("listRevisions returned %d revisions, want 2", len(revs))
	}
	if revs[0].RevisionID != committed.RevisionID {
		t.Errorf("head revision = %q, want %q", revs[0].RevisionID, committed.RevisionID)
	}
	if revs[1].RevisionID != originalRevision {
		t.Errorf("oldest revision = %q, want %q", revs[1].RevisionID, originalRevision)
	}

	// rollback to the original revision: fresh id + timestamp, becomes head
	rollbacked, err := client.RollbackSchema(ctx, "go-lifecycle", originalRevision)
	if err != nil {
		t.Fatalf("rollback schema: %v", err)
	}
	if rollbacked.RevisionID == "" || rollbacked.RevisionID == originalRevision || rollbacked.RevisionID == committed.RevisionID {
		t.Errorf("rollback revisionId = %q, want a fresh id distinct from %q and %q", rollbacked.RevisionID, originalRevision, committed.RevisionID)
	}
	if rollbacked.Definition != testAvroDefinition {
		t.Errorf("rollback definition = %q, want verbatim copy of %q", rollbacked.Definition, testAvroDefinition)
	}
	if rollbacked.Type != pubsub.SchemaAvro {
		t.Errorf("rollback type = %v, want %v", rollbacked.Type, pubsub.SchemaAvro)
	}

	revs = listRevisions(t, client, ctx, "go-lifecycle", pubsub.SchemaViewUnspecified)
	if len(revs) != 3 {
		t.Fatalf("listRevisions after rollback returned %d, want 3", len(revs))
	}
	if revs[0].RevisionID != rollbacked.RevisionID {
		t.Errorf("rollback head = %q, want %q", revs[0].RevisionID, rollbacked.RevisionID)
	}

	// get a specific revision by @revisionId
	specific, err := client.Schema(ctx, "go-lifecycle@"+originalRevision, pubsub.SchemaViewUnspecified)
	if err != nil {
		t.Fatalf("get revision: %v", err)
	}
	if specific.RevisionID != originalRevision {
		t.Errorf("revision get id = %q, want %q", specific.RevisionID, originalRevision)
	}
	if specific.Definition != testAvroDefinition {
		t.Errorf("revision get definition = %q, want %q", specific.Definition, testAvroDefinition)
	}

	// deleteRevision of the head (the rollback revision); the committed
	// revision becomes the head again
	remaining, err := client.DeleteSchemaRevision(ctx, "go-lifecycle", rollbacked.RevisionID)
	if err != nil {
		t.Fatalf("delete schema revision: %v", err)
	}
	if remaining.RevisionID != committed.RevisionID {
		t.Errorf("after delete head revisionId = %q, want %q", remaining.RevisionID, committed.RevisionID)
	}

	revs = listRevisions(t, client, ctx, "go-lifecycle", pubsub.SchemaViewUnspecified)
	if len(revs) != 2 {
		t.Fatalf("listRevisions after delete returned %d, want 2", len(revs))
	}
	for _, r := range revs {
		if r.RevisionID == rollbacked.RevisionID {
			t.Errorf("deleted revision %q still present", rollbacked.RevisionID)
		}
	}

	// delete removes the schema; later get fails NotFound
	if err := client.DeleteSchema(ctx, "go-lifecycle"); err != nil {
		t.Fatalf("delete schema: %v", err)
	}
	_, err = client.Schema(ctx, "go-lifecycle", pubsub.SchemaViewUnspecified)
	expectCode(t, err, codes.NotFound, "get after delete")
}

// TestSchemaValidationErrors covers the malformed-input and missing-schema error paths.
func TestSchemaValidationErrors(t *testing.T) {
	em := testutil.Start(t)
	client := newSchemaTestClient(t, em)
	ctx := context.Background()

	// get on a missing schema fails NotFound
	_, err := client.Schema(ctx, "missing-schema", pubsub.SchemaViewUnspecified)
	expectCode(t, err, codes.NotFound, "get missing schema")

	// ValidateSchema with an empty definition fails InvalidArgument
	_, err = client.ValidateSchema(ctx, pubsub.SchemaConfig{
		Type:       pubsub.SchemaAvro,
		Definition: "",
	})
	expectCode(t, err, codes.InvalidArgument, "validate empty definition")

	// ValidateSchema with an unspecified type fails InvalidArgument
	_, err = client.ValidateSchema(ctx, pubsub.SchemaConfig{
		Type:       pubsub.SchemaTypeUnspecified,
		Definition: testAvroDefinition,
	})
	expectCode(t, err, codes.InvalidArgument, "validate unspecified type")

	// ValidateMessageWithConfig with an empty definition fails InvalidArgument
	_, err = client.ValidateMessageWithConfig(ctx, []byte("hello"), pubsub.EncodingJSON, pubsub.SchemaConfig{
		Type:       pubsub.SchemaAvro,
		Definition: "",
	})
	expectCode(t, err, codes.InvalidArgument, "validateMessage ad-hoc empty definition")

	// ValidateMessageWithID with a missing schema fails NotFound
	_, err = client.ValidateMessageWithID(ctx, []byte("hello"), pubsub.EncodingJSON, "missing-schema")
	expectCode(t, err, codes.NotFound, "validateMessage missing schema")

	// ValidateSchema on a valid config succeeds
	if _, err := client.ValidateSchema(ctx, pubsub.SchemaConfig{
		Type:       pubsub.SchemaAvro,
		Definition: testAvroDefinition,
	}); err != nil {
		t.Fatalf("validate valid schema: %v", err)
	}

	// ValidateMessageWithID on an existing schema succeeds
	if _, err := client.CreateSchema(ctx, "go-validate", pubsub.SchemaConfig{
		Type:       pubsub.SchemaAvro,
		Definition: testAvroDefinition,
	}); err != nil {
		t.Fatalf("create validate schema: %v", err)
	}
	if _, err := client.ValidateMessageWithID(ctx, []byte("hello"), pubsub.EncodingJSON, "go-validate"); err != nil {
		t.Fatalf("validateMessage with id: %v", err)
	}
	if _, err := client.ValidateMessageWithConfig(ctx, []byte("hello"), pubsub.EncodingJSON, pubsub.SchemaConfig{
		Type:       pubsub.SchemaAvro,
		Definition: testAvroDefinition,
	}); err != nil {
		t.Fatalf("validateMessage with config: %v", err)
	}

	// deleteRevision of the only revision fails InvalidArgument
	got, err := client.Schema(ctx, "go-validate", pubsub.SchemaViewUnspecified)
	if err != nil {
		t.Fatalf("get schema: %v", err)
	}
	_, err = client.DeleteSchemaRevision(ctx, "go-validate", got.RevisionID)
	expectCode(t, err, codes.InvalidArgument, "delete only revision")
}

// TestSchemaREST covers the REST surface directly against the emulator.
func TestSchemaREST(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/v1/projects/" + project + "/schemas"

	// create
	resp, body := doJSON(t, http.MethodPost, base+"?schemaId=go-rest", map[string]any{
		"type":       "AVRO",
		"definition": testAvroDefinition,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	var created struct {
		Name               string `json:"name"`
		Type               string `json:"type"`
		Definition         string `json:"definition"`
		RevisionID         string `json:"revisionId"`
		RevisionCreateTime string `json:"revisionCreateTime"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decode create response: %v %s", err, body)
	}
	if created.Name != "projects/"+project+"/schemas/go-rest" {
		t.Errorf("create name = %q", created.Name)
	}
	if created.Type != "AVRO" {
		t.Errorf("create type = %q, want AVRO", created.Type)
	}
	if created.Definition != testAvroDefinition {
		t.Errorf("create definition = %q, want %q", created.Definition, testAvroDefinition)
	}
	if created.RevisionID == "" {
		t.Error("create revisionId is empty")
	}
	originalRevision := created.RevisionID

	// duplicate create -> 409
	resp, _ = doJSON(t, http.MethodPost, base+"?schemaId=go-rest", map[string]any{
		"type":       "AVRO",
		"definition": testAvroDefinition,
	})
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("duplicate create status = %d, want 409", resp.StatusCode)
	}

	// get FULL (unset)
	resp, body = doJSON(t, http.MethodGet, base+"/go-rest", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get: %d %s", resp.StatusCode, body)
	}
	var full struct {
		Name       string `json:"name"`
		Definition string `json:"definition"`
		RevisionID string `json:"revisionId"`
		Type       string `json:"type"`
	}
	if err := json.Unmarshal(body, &full); err != nil {
		t.Fatalf("decode get response: %v %s", err, body)
	}
	if full.Definition != testAvroDefinition {
		t.Errorf("get FULL definition = %q, want %q", full.Definition, testAvroDefinition)
	}

	// get BASIC
	resp, body = doJSON(t, http.MethodGet, base+"/go-rest?view=BASIC", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get BASIC: %d %s", resp.StatusCode, body)
	}
	var basic struct {
		Definition string `json:"definition"`
	}
	if err := json.Unmarshal(body, &basic); err != nil {
		t.Fatalf("decode BASIC get response: %v %s", err, body)
	}
	if basic.Definition != "" {
		t.Errorf("get BASIC definition = %q, want empty", basic.Definition)
	}

	// list
	resp, body = doJSON(t, http.MethodGet, base, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}
	var list struct {
		Schemas []struct {
			Name string `json:"name"`
		} `json:"schemas"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode list response: %v %s", err, body)
	}
	found := false
	for _, s := range list.Schemas {
		if s.Name == "projects/"+project+"/schemas/go-rest" {
			found = true
		}
	}
	if !found {
		t.Errorf("go-rest not in list response: %s", body)
	}

	// get missing schema -> 404
	resp, _ = doJSON(t, http.MethodGet, base+"/missing", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("get missing status = %d, want 404", resp.StatusCode)
	}

	// commit
	resp, body = doJSON(t, http.MethodPost, base+"/go-rest:commit", map[string]any{
		"schema": map[string]any{
			"type":       "AVRO",
			"definition": `{"type":"record","name":"Updated","fields":[]}`,
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("commit: %d %s", resp.StatusCode, body)
	}
	var committed struct {
		RevisionID string `json:"revisionId"`
	}
	if err := json.Unmarshal(body, &committed); err != nil {
		t.Fatalf("decode commit response: %v %s", err, body)
	}
	if committed.RevisionID == "" || committed.RevisionID == originalRevision {
		t.Errorf("commit revisionId = %q, want a fresh id (old %q)", committed.RevisionID, originalRevision)
	}

	// listRevisions
	resp, body = doJSON(t, http.MethodGet, base+"/go-rest:listRevisions", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("listRevisions: %d %s", resp.StatusCode, body)
	}
	var revs struct {
		Schemas []struct {
			RevisionID string `json:"revisionId"`
		} `json:"schemas"`
	}
	if err := json.Unmarshal(body, &revs); err != nil {
		t.Fatalf("decode listRevisions response: %v %s", err, body)
	}
	if len(revs.Schemas) != 2 {
		t.Fatalf("listRevisions returned %d, want 2", len(revs.Schemas))
	}
	if revs.Schemas[0].RevisionID != committed.RevisionID {
		t.Errorf("listRevisions head = %q, want %q", revs.Schemas[0].RevisionID, committed.RevisionID)
	}

	// rollback (back to the original revision; fresh id, becomes head)
	resp, body = doJSON(t, http.MethodPost, base+"/go-rest:rollback", map[string]any{
		"revisionId": originalRevision,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rollback: %d %s", resp.StatusCode, body)
	}
	var rolledBack struct {
		RevisionID string `json:"revisionId"`
	}
	if err := json.Unmarshal(body, &rolledBack); err != nil {
		t.Fatalf("decode rollback response: %v %s", err, body)
	}
	if rolledBack.RevisionID == "" || rolledBack.RevisionID == originalRevision || rolledBack.RevisionID == committed.RevisionID {
		t.Errorf("rollback revisionId = %q, want a fresh id", rolledBack.RevisionID)
	}

	// deleteRevision of the rollback revision; the committed revision becomes head
	resp, body = doJSON(t, http.MethodDelete, base+"/go-rest@"+rolledBack.RevisionID+":deleteRevision", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("deleteRevision: %d %s", resp.StatusCode, body)
	}
	var remaining struct {
		RevisionID string `json:"revisionId"`
	}
	if err := json.Unmarshal(body, &remaining); err != nil {
		t.Fatalf("decode deleteRevision response: %v %s", err, body)
	}
	if remaining.RevisionID != committed.RevisionID {
		t.Errorf("deleteRevision head = %q, want %q", remaining.RevisionID, committed.RevisionID)
	}

	// validate
	resp, _ = doJSON(t, http.MethodPost, base[:len(base)-len("/schemas")]+"/schemas:validate", map[string]any{
		"schema": map[string]any{
			"type":       "AVRO",
			"definition": testAvroDefinition,
		},
	})
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("validate status = %d, want 204", resp.StatusCode)
	}

	// validateMessage (valid, stored schema by name)
	resp, _ = doJSON(t, http.MethodPost, base[:len(base)-len("/schemas")]+"/schemas:validateMessage", map[string]any{
		"name":    "projects/" + project + "/schemas/go-rest",
		"message": "aGVsbG8=",
	})
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("validateMessage status = %d, want 204", resp.StatusCode)
	}

	// validateMessage with neither name nor schema -> 400
	resp, body = doJSON(t, http.MethodPost, base[:len(base)-len("/schemas")]+"/schemas:validateMessage", map[string]any{
		"message": "aGVsbG8=",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("validateMessage without name/schema status = %d, want 400 (body %s)", resp.StatusCode, body)
	}

	// delete the schema; later get fails 404
	resp, _ = doJSON(t, http.MethodDelete, base+"/go-rest", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("delete status = %d, want 204", resp.StatusCode)
	}
	resp, _ = doJSON(t, http.MethodGet, base+"/go-rest", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("get after delete status = %d, want 404", resp.StatusCode)
	}
}

// TestSchemaCreateEdgeCases covers the create/list edge cases: required parent,
// full-name schemaId in the request, and project-scoped listing.
func TestSchemaCreateEdgeCases(t *testing.T) {
	em := testutil.Start(t)
	t.Setenv("PUBSUB_EMULATOR_HOST", em.Host)
	t.Setenv("PUBSUB_PROJECT_ID", project)
	ctx := context.Background()

	conn, err := grpc.NewClient(em.Host, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	raw := pb.NewSchemaServiceClient(conn)
	client, err := pubsub.NewSchemaClient(ctx, project,
		option.WithGRPCConn(conn),
		option.WithoutAuthentication(),
	)
	if err != nil {
		t.Fatalf("schema client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	// empty parent -> InvalidArgument
	_, err = raw.CreateSchema(ctx, &pb.CreateSchemaRequest{
		SchemaId: "go-no-parent",
		Schema:   &pb.Schema{Type: pb.Schema_AVRO, Definition: testAvroDefinition},
	})
	expectCode(t, err, codes.InvalidArgument, "empty parent")

	// schemaId given as the full resource name
	fullName := "projects/" + project + "/schemas/go-fullname"
	created, err := raw.CreateSchema(ctx, &pb.CreateSchemaRequest{
		Parent:   "projects/" + project,
		SchemaId: fullName,
		Schema:   &pb.Schema{Type: pb.Schema_AVRO, Definition: testAvroDefinition},
	})
	if err != nil {
		t.Fatalf("create with full-name schemaId: %v", err)
	}
	if created.Name != fullName {
		t.Errorf("created.Name = %q, want %q", created.Name, fullName)
	}
	if _, err := client.Schema(ctx, "go-fullname", pubsub.SchemaViewUnspecified); err != nil {
		t.Errorf("get go-fullname via high-level client: %v", err)
	}

	// cross-project list isolation
	_, err = raw.CreateSchema(ctx, &pb.CreateSchemaRequest{
		Parent:   "projects/other-project",
		SchemaId: "go-cross",
		Schema:   &pb.Schema{Type: pb.Schema_AVRO, Definition: testAvroDefinition},
	})
	if err != nil {
		t.Fatalf("create cross-project schema: %v", err)
	}
	namesIn := func(parent string) []string {
		t.Helper()
		resp, err := raw.ListSchemas(ctx, &pb.ListSchemasRequest{Parent: parent})
		if err != nil {
			t.Fatalf("list %s: %v", parent, err)
		}
		out := make([]string, 0)
		for _, s := range resp.GetSchemas() {
			out = append(out, s.GetName())
		}
		return out
	}
	for _, n := range namesIn("projects/" + project) {
		if strings.Contains(n, "go-cross") {
			t.Errorf("local list contains cross-project schema %q", n)
		}
	}
	otherNames := namesIn("projects/other-project")
	found := false
	for _, n := range otherNames {
		if n == "projects/other-project/schemas/go-cross" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("other-project list missing go-cross: %v", otherNames)
	}

	// REST create without schemaId assigns a generated id; GET returns it
	base := "http://" + em.Host + "/v1/projects/test-project/schemas"
	resp, body := doJSON(t, http.MethodPost, base, map[string]any{
		"type":       "AVRO",
		"definition": testAvroDefinition,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("REST create without schemaId: %d %s", resp.StatusCode, body)
	}
	var createdRest struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body, &createdRest); err != nil {
		t.Fatalf("decode REST create response: %v %s", err, body)
	}
	if !strings.HasPrefix(createdRest.Name, "projects/test-project/schemas/schema-") {
		t.Errorf("REST created name = %q, want prefix projects/test-project/schemas/schema-", createdRest.Name)
	}
	resp, body = doJSON(t, http.MethodGet, "http://"+em.Host+"/v1/"+createdRest.Name, nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("REST get generated schema: %d %s", resp.StatusCode, body)
	}
}
