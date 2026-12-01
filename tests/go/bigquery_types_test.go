package gcplocaltest

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

// TestBigQueryQueryReturnsTypedColumns verifies the query response schema
// reports the original BigQuery types (INTEGER, FLOAT, BOOLEAN, STRING)
// rather than coercing everything to STRING.
func TestBigQueryQueryReturnsTypedColumns(t *testing.T) {
	em := testutil.Start(t)
	base := em.URL("/bigquery/v2/projects/" + project)

	if resp, body := doJSON(t, http.MethodPost, base+"/datasets", map[string]any{
		"datasetReference": map[string]any{"datasetId": "typed_ds"},
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("dataset: %d %s", resp.StatusCode, body)
	}
	if resp, body := doJSON(t, http.MethodPost, base+"/datasets/typed_ds/tables", map[string]any{
		"tableReference": map[string]any{"tableId": "mixed"},
		"schema": map[string]any{
			"fields": []map[string]any{
				{"name": "id", "type": "INTEGER"},
				{"name": "ratio", "type": "FLOAT"},
				{"name": "active", "type": "BOOLEAN"},
				{"name": "label", "type": "STRING"},
			},
		},
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("table: %d %s", resp.StatusCode, body)
	}
	if resp, body := doJSON(t, http.MethodPost, base+"/datasets/typed_ds/tables/mixed/insertAll", map[string]any{
		"rows": []map[string]any{{"json": map[string]any{"id": 1, "ratio": 1.5, "active": true, "label": "x"}}},
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("insert: %d %s", resp.StatusCode, body)
	}

	resp, body := doJSON(t, http.MethodPost, base+"/queries", map[string]any{
		"query": "SELECT id, ratio, active, label FROM typed_ds.mixed",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("query: %d %s", resp.StatusCode, body)
	}
	var qr struct {
		Schema struct {
			Fields []struct {
				Name string `json:"name"`
				Type string `json:"type"`
			} `json:"fields"`
		} `json:"schema"`
	}
	if err := json.Unmarshal(body, &qr); err != nil {
		t.Fatalf("decode: %v", err)
	}
	want := map[string]string{
		"id":     "INTEGER",
		"ratio":  "FLOAT",
		"active": "BOOLEAN",
		"label":  "STRING",
	}
	if len(qr.Schema.Fields) != len(want) {
		t.Fatalf("expected %d fields, got %d (%+v)", len(want), len(qr.Schema.Fields), qr.Schema.Fields)
	}
	for _, f := range qr.Schema.Fields {
		if want[f.Name] != f.Type {
			t.Errorf("%s: got %s, want %s", f.Name, f.Type, want[f.Name])
		}
	}
}

// TestBigQueryAggregateColumnTypes verifies that columns produced by
// aggregate expressions get BigQuery types from the SELECT-list expression,
// not a STRING fallback.
func TestBigQueryAggregateColumnTypes(t *testing.T) {
	em := testutil.Start(t)
	base := em.URL("/bigquery/v2/projects/" + project)

	if resp, body := doJSON(t, http.MethodPost, base+"/datasets", map[string]any{
		"datasetReference": map[string]any{"datasetId": "agg_ds"},
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("dataset: %d %s", resp.StatusCode, body)
	}
	if resp, body := doJSON(t, http.MethodPost, base+"/datasets/agg_ds/tables", map[string]any{
		"tableReference": map[string]any{"tableId": "agg"},
		"schema": map[string]any{
			"fields": []map[string]any{
				{"name": "id", "type": "INTEGER"},
				{"name": "ratio", "type": "FLOAT"},
				{"name": "active", "type": "BOOLEAN"},
				{"name": "label", "type": "STRING"},
			},
		},
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("table: %d %s", resp.StatusCode, body)
	}
	if resp, body := doJSON(t, http.MethodPost, base+"/datasets/agg_ds/tables/agg/insertAll", map[string]any{
		"rows": []map[string]any{
			{"json": map[string]any{"id": 1, "ratio": 1.5, "active": true, "label": "a"}},
			{"json": map[string]any{"id": 2, "ratio": 2.5, "active": false, "label": "b"}},
		},
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("insert: %d %s", resp.StatusCode, body)
	}

	tests := []struct {
		name  string
		query string
		want  map[string]string
	}{
		{
			name:  "aliased",
			query: "SELECT COUNT(*) AS n, SUM(id) AS s FROM agg_ds.agg",
			want:  map[string]string{"n": "INTEGER", "s": "INTEGER"},
		},
		{
			name:  "unaliased",
			query: "SELECT COUNT(*), SUM(id) FROM agg_ds.agg",
			want:  map[string]string{"COUNT(*)": "INTEGER", "SUM(id)": "INTEGER"},
		},
		{
			name:  "avg",
			query: "SELECT AVG(ratio) FROM agg_ds.agg",
			want:  map[string]string{"AVG(ratio)": "FLOAT"},
		},
		{
			name:  "sum float and min bool",
			query: "SELECT SUM(ratio), MIN(active) FROM agg_ds.agg",
			want:  map[string]string{"SUM(ratio)": "FLOAT", "MIN(active)": "BOOLEAN"},
		},
		{
			name:  "sum over string",
			query: "SELECT SUM(label) FROM agg_ds.agg",
			want:  map[string]string{"SUM(label)": "STRING"},
		},
		{
			name:  "distinct",
			query: "SELECT DISTINCT label FROM agg_ds.agg",
			want:  map[string]string{"label": "STRING"},
		},
		{
			name:  "literals",
			query: "SELECT 42, 1.5, 'x' FROM agg_ds.agg",
			want:  map[string]string{"42": "INTEGER", "1.5": "FLOAT", "'x'": "STRING"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := doJSON(t, http.MethodPost, base+"/queries", map[string]any{"query": tc.query})
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("query: %d %s", resp.StatusCode, body)
			}
			var qr struct {
				Schema struct {
					Fields []struct {
						Name string `json:"name"`
						Type string `json:"type"`
					} `json:"fields"`
				} `json:"schema"`
			}
			if err := json.Unmarshal(body, &qr); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if len(qr.Schema.Fields) != len(tc.want) {
				t.Fatalf("expected %d fields, got %d (%+v)", len(tc.want), len(qr.Schema.Fields), qr.Schema.Fields)
			}
			for _, f := range qr.Schema.Fields {
				if tc.want[f.Name] != f.Type {
					t.Errorf("%s: got %s, want %s", f.Name, f.Type, tc.want[f.Name])
				}
			}
		})
	}
}
