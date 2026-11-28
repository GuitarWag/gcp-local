package cloudsql

import (
	"net/http"
	"slices"

	"github.com/GuitarWag/gcp-local/internal/httpresp"
)

// Flag is the sqladmin v1beta4 Flag resource. minValue and maxValue are
// int64 values carried as strings, matching the discovery document.
type Flag struct {
	Kind                string   `json:"kind"`
	Name                string   `json:"name"`
	Type                string   `json:"type"`
	AppliesTo           []string `json:"appliesTo"`
	RequiresRestart     bool     `json:"requiresRestart"`
	MinValue            string   `json:"minValue,omitempty"`
	MaxValue            string   `json:"maxValue,omitempty"`
	AllowedStringValues []string `json:"allowedStringValues,omitempty"`
}

// flagTable is the static flags.list catalog. Versions come from the real
// enum values the emulator's instances use (POSTGRES_15 default, MYSQL_8_0).
var flagTable = []Flag{
	{
		Kind:            "sql#flag",
		Name:            "max_connections",
		Type:            "INTEGER",
		AppliesTo:       []string{"MYSQL_8_0", "MYSQL_8_4"},
		RequiresRestart: true,
		MinValue:        "1",
		MaxValue:        "100000",
	},
	{
		Kind:            "sql#flag",
		Name:            "autocommit",
		Type:            "BOOLEAN",
		AppliesTo:       []string{"POSTGRES_15", "POSTGRES_16", "POSTGRES_17"},
		RequiresRestart: true,
	},
	{
		Kind:      "sql#flag",
		Name:      "character_set_server",
		Type:      "STRING",
		AppliesTo: []string{"MYSQL_8_0", "MYSQL_8_4"},
	},
	{
		Kind:                "sql#flag",
		Name:                "sql_mode",
		Type:                "STRING",
		AppliesTo:           []string{"MYSQL_8_0", "MYSQL_8_4"},
		AllowedStringValues: []string{"ANSI", "TRADITIONAL", "STRICT_TRANS_TABLES"},
	},
	{
		Kind:      "sql#flag",
		Name:      "wait_timeout",
		Type:      "INTEGER",
		AppliesTo: []string{"MYSQL_8_0", "MYSQL_8_4"},
		MinValue:  "1",
		MaxValue:  "2147483",
	},
	{
		Kind:      "sql#flag",
		Name:      "standard_conforming_strings",
		Type:      "BOOLEAN",
		AppliesTo: []string{"POSTGRES_15", "POSTGRES_16", "POSTGRES_17"},
	},
	{
		Kind:      "sql#flag",
		Name:      "log_min_duration_statement",
		Type:      "INTEGER",
		AppliesTo: []string{"POSTGRES_15", "POSTGRES_16", "POSTGRES_17"},
		MinValue:  "-1",
		MaxValue:  "2147483",
	},
}

// handleFlags serves flags.list at /sql/v1beta4/flags, outside the
// projects/ prefix. Only GET is defined on the path.
func (s *Service) handleFlags(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	version := r.URL.Query().Get("databaseVersion")
	items := make([]Flag, 0, len(flagTable))
	for _, f := range flagTable {
		if version != "" && !slices.Contains(f.AppliesTo, version) {
			continue
		}
		items = append(items, f)
	}
	writeJSON(w, http.StatusOK, struct {
		Kind  string `json:"kind"`
		Items []Flag `json:"items"`
	}{Kind: "sql#flagsList", Items: items})
}
