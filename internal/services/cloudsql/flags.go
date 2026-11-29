package cloudsql

import (
	"net/http"
	"slices"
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
		Kind:            kindFlag,
		Name:            "max_connections",
		Type:            flagInteger,
		AppliesTo:       []string{verMySQL80, verMySQL84},
		RequiresRestart: true,
		MinValue:        "1",
		MaxValue:        "100000",
	},
	{
		Kind:            kindFlag,
		Name:            "autocommit",
		Type:            "BOOLEAN",
		AppliesTo:       []string{verPG15, verPG16, verPG17},
		RequiresRestart: true,
	},
	{
		Kind:      kindFlag,
		Name:      "character_set_server",
		Type:      "STRING",
		AppliesTo: []string{verMySQL80, verMySQL84},
	},
	{
		Kind:                kindFlag,
		Name:                "sql_mode",
		Type:                "STRING",
		AppliesTo:           []string{verMySQL80, verMySQL84},
		AllowedStringValues: []string{"ANSI", "TRADITIONAL", "STRICT_TRANS_TABLES"},
	},
	{
		Kind:      kindFlag,
		Name:      "wait_timeout",
		Type:      flagInteger,
		AppliesTo: []string{verMySQL80, verMySQL84},
		MinValue:  "1",
		MaxValue:  "2147483",
	},
	{
		Kind:      kindFlag,
		Name:      "standard_conforming_strings",
		Type:      "BOOLEAN",
		AppliesTo: []string{verPG15, verPG16, verPG17},
	},
	{
		Kind:      kindFlag,
		Name:      "log_min_duration_statement",
		Type:      flagInteger,
		AppliesTo: []string{verPG15, verPG16, verPG17},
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
