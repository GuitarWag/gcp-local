package bigquery

import (
	"regexp"
	"strconv"
	"time"
)

// Rejects hostile ids before they reach SQLite DDL/DML interpolation.
var validIdent = regexp.MustCompile(`^[A-Za-z0-9_\-]+$`)

const (
	kindKey   = "kind"
	tablesSeg = "tables"

	// sqliteTypeReal is the SQLite storage type for float columns.
	sqliteTypeReal = "REAL"
)

// BigQuery type names shared by schema translation and query results.
const (
	bqTypeString  = "STRING"
	bqTypeInteger = "INTEGER"
	bqTypeFloat   = "FLOAT"
	bqTypeBoolean = "BOOLEAN"
)

type datasetReference struct {
	ProjectID string `json:"projectId"`
	DatasetID string `json:"datasetId"`
}

type tableReference struct {
	ProjectID string `json:"projectId"`
	DatasetID string `json:"datasetId"`
	TableID   string `json:"tableId"`
}

type jobReference struct {
	ProjectID string `json:"projectId"`
	JobID     string `json:"jobId"`
	Location  string `json:"location,omitempty"`
}

type dataset struct {
	ID               string           `json:"datasetId"`
	Kind             string           `json:"kind"`
	DatasetReference datasetReference `json:"datasetReference"`
	CreateTime       time.Time        `json:"creationTime"`
}

type table struct {
	ID               string         `json:"id,omitempty"`
	TableReference   tableReference `json:"tableReference"`
	Kind             string         `json:"kind"`
	Type             string         `json:"type"`
	Schema           tableSchema    `json:"schema"`
	CreateTime       string         `json:"creationTime"`
	LastModifiedTime string         `json:"lastModifiedTime"`
	DatasetID        string         `json:"-"` // console only
	Raw              map[string]any `json:"-"`
}

type tableSchema struct {
	Fields []schemaField `json:"fields"`
}

type schemaField struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Mode string `json:"mode,omitempty"`
}

type insertAllRequest struct {
	Rows []struct {
		InsertID string         `json:"insertId"`
		JSON     map[string]any `json:"json"`
	} `json:"rows"`
}

type queryRequest struct {
	Query     string `json:"query"`
	UseLegacy *bool  `json:"useLegacySql,omitempty"`
}

type queryResponseSchema struct {
	Fields []schemaField `json:"fields"`
}

type queryResponse struct {
	Kind         string              `json:"kind,omitempty"`
	JobComplete  bool                `json:"jobComplete"`
	Schema       queryResponseSchema `json:"schema"`
	Rows         []row               `json:"rows"`
	TotalRows    string              `json:"totalRows"`
	JobReference *jobReference       `json:"jobReference,omitempty"`
}

// millisNow formats the current time as epoch milliseconds, the shape the
// BigQuery API uses for creationTime and lastModifiedTime.
func millisNow() string {
	return strconv.FormatInt(time.Now().UnixMilli(), 10)
}

type row struct {
	F []cell `json:"f"`
}

type cell struct {
	V any `json:"v"`
}
