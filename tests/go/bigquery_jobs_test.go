package gcplocaltest

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

// The real bigquery client reads tableReference from every table resource
// and raises KeyError when it is missing.
func TestBigQueryTableReferenceShape(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/bigquery/v2/projects/" + project

	resp, body := doJSON(t, http.MethodPost, base+"/datasets", map[string]any{
		"datasetReference": map[string]any{"datasetId": "refds"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create dataset: %d %s", resp.StatusCode, body)
	}

	resp, body = doJSON(t, http.MethodPost, base+"/datasets/refds/tables", map[string]any{
		"tableReference": map[string]any{"tableId": "reft"},
		"schema": map[string]any{
			"fields": []map[string]any{{"name": "id", "type": "INTEGER"}},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create table: %d %s", resp.StatusCode, body)
	}
	var created struct {
		ID             string `json:"id"`
		Kind           string `json:"kind"`
		Type           string `json:"type"`
		TableReference struct {
			ProjectID string `json:"projectId"`
			DatasetID string `json:"datasetId"`
			TableID   string `json:"tableId"`
		} `json:"tableReference"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if created.Kind != "bigquery#table" || created.Type != "TABLE" {
		t.Errorf("kind/type = %q/%q", created.Kind, created.Type)
	}
	if created.ID != project+":refds.reft" {
		t.Errorf("id = %q", created.ID)
	}
	want := project + "|refds|reft"
	got := created.TableReference.ProjectID + "|" + created.TableReference.DatasetID + "|" + created.TableReference.TableID
	if got != want {
		t.Errorf("tableReference = %q, want %q", got, want)
	}

	resp, body = doJSON(t, http.MethodGet, base+"/datasets/refds/tables/reft", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get table: %d %s", resp.StatusCode, body)
	}
	var fetched map[string]any
	if err := json.Unmarshal(body, &fetched); err != nil {
		t.Fatalf("decode get: %v", err)
	}
	ref, ok := fetched["tableReference"].(map[string]any)
	if !ok {
		t.Fatalf("tableReference missing from table item: %s", body)
	}
	if ref["tableId"] != "reft" || ref["datasetId"] != "refds" || ref["projectId"] != project {
		t.Errorf("tableReference = %v", ref)
	}
}

// The real clients insert a job (or call jobs.query) and then read the
// job resource and the query results back by job id.
func TestBigQueryJobAndQueryResults(t *testing.T) {
	em := testutil.Start(t)
	base := "http://" + em.Host + "/bigquery/v2/projects/" + project

	resp, body := doJSON(t, http.MethodPost, base+"/datasets", map[string]any{
		"datasetReference": map[string]any{"datasetId": "jobds"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create dataset: %d %s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodPost, base+"/datasets/jobds/tables", map[string]any{
		"tableReference": map[string]any{"tableId": "jobt"},
		"schema": map[string]any{
			"fields": []map[string]any{
				{"name": "id", "type": "INTEGER"},
				{"name": "label", "type": "STRING"},
			},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create table: %d %s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodPost, base+"/datasets/jobds/tables/jobt/insertAll", map[string]any{
		"rows": []map[string]any{
			{"json": map[string]any{"id": 1, "label": "alpha"}},
			{"json": map[string]any{"id": 2, "label": "beta"}},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("insertAll: %d %s", resp.StatusCode, body)
	}

	// jobs.query: POST /queries returns rows plus a jobReference.
	resp, body = doJSON(t, http.MethodPost, base+"/queries", map[string]any{
		"query": "SELECT label FROM jobds.jobt ORDER BY id",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("jobs.query: %d %s", resp.StatusCode, body)
	}
	var qr struct {
		Kind         string `json:"kind"`
		JobComplete  bool   `json:"jobComplete"`
		JobReference struct {
			ProjectID string `json:"projectId"`
			JobID     string `json:"jobId"`
		} `json:"jobReference"`
		Rows []struct {
			F []struct {
				V string `json:"v"`
			} `json:"f"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(body, &qr); err != nil {
		t.Fatalf("decode jobs.query: %v", err)
	}
	if qr.Kind != "bigquery#getQueryResultsResponse" || !qr.JobComplete {
		t.Errorf("kind/jobComplete = %q/%v", qr.Kind, qr.JobComplete)
	}
	if qr.JobReference.JobID == "" || qr.JobReference.ProjectID != project {
		t.Errorf("jobReference = %+v", qr.JobReference)
	}
	if len(qr.Rows) != 2 || qr.Rows[0].F[0].V != "alpha" || qr.Rows[1].F[0].V != "beta" {
		t.Errorf("rows = %+v", qr.Rows)
	}
	jobID := qr.JobReference.JobID

	// jobs.get: the client refreshes the job before reading results.
	resp, body = doJSON(t, http.MethodGet, base+"/jobs/"+jobID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("jobs.get: %d %s", resp.StatusCode, body)
	}
	var job struct {
		Kind   string `json:"kind"`
		Status struct {
			State string `json:"state"`
		} `json:"status"`
		JobReference struct {
			JobID string `json:"jobId"`
		} `json:"jobReference"`
	}
	if err := json.Unmarshal(body, &job); err != nil {
		t.Fatalf("decode jobs.get: %v", err)
	}
	if job.Kind != "bigquery#job" || job.Status.State != "DONE" || job.JobReference.JobID != jobID {
		t.Errorf("job = %+v", job)
	}

	// jobs.getQueryResults returns the same rows by job id.
	resp, body = doJSON(t, http.MethodGet, base+"/queries/"+jobID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("jobs.getQueryResults: %d %s", resp.StatusCode, body)
	}
	var again struct {
		JobComplete bool `json:"jobComplete"`
		Rows        []struct {
			F []struct {
				V string `json:"v"`
			} `json:"f"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(body, &again); err != nil {
		t.Fatalf("decode jobs.getQueryResults: %v", err)
	}
	if !again.JobComplete || len(again.Rows) != 2 {
		t.Errorf("results = %+v", again)
	}

	// jobs.insert: the Go client path — insert a job, then fetch results.
	resp, body = doJSON(t, http.MethodPost, base+"/jobs", map[string]any{
		"configuration": map[string]any{
			"query": map[string]any{"query": "SELECT id FROM jobds.jobt ORDER BY id DESC"},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("jobs.insert: %d %s", resp.StatusCode, body)
	}
	var inserted struct {
		Status struct {
			State string `json:"state"`
		} `json:"status"`
		JobReference struct {
			JobID string `json:"jobId"`
		} `json:"jobReference"`
	}
	if err := json.Unmarshal(body, &inserted); err != nil {
		t.Fatalf("decode jobs.insert: %v", err)
	}
	if inserted.Status.State != "DONE" || inserted.JobReference.JobID == "" {
		t.Errorf("inserted job = %+v", inserted)
	}
	resp, body = doJSON(t, http.MethodGet, base+"/queries/"+inserted.JobReference.JobID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("getQueryResults for inserted job: %d %s", resp.StatusCode, body)
	}
	var desc struct {
		Rows []struct {
			F []struct {
				V string `json:"v"`
			} `json:"f"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(body, &desc); err != nil {
		t.Fatalf("decode inserted results: %v", err)
	}
	if len(desc.Rows) != 2 || desc.Rows[0].F[0].V != "2" || desc.Rows[1].F[0].V != "1" {
		t.Errorf("inserted job rows = %+v", desc.Rows)
	}

	// Unknown job ids are 404s, not empty bodies.
	resp, _ = doJSON(t, http.MethodGet, base+"/queries/job-unknown", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown query job = %d, want 404", resp.StatusCode)
	}
	resp, _ = doJSON(t, http.MethodGet, base+"/jobs/job-unknown", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown job = %d, want 404", resp.StatusCode)
	}
}
