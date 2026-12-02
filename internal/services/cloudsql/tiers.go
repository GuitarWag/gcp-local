package cloudsql

import (
	"net/http"
)

const kindTier = "sql#tier"

const (
	regionUsEast1    = "us-east1"
	regionUsWest1    = "us-west1"
	regionEuropeWest = "europe-west1"
	regionAsiaEast1  = "asia-east1"
)

// Tier is the sqladmin v1beta4 Tier resource. RAM and DiskQuota are int64
// values carried as strings, matching the discovery document.
type Tier struct {
	Kind      string   `json:"kind"`
	Tier      string   `json:"tier"`
	RAM       string   `json:"RAM"`
	DiskQuota string   `json:"DiskQuota"`
	Region    []string `json:"region"`
}

// tierTable is the static tiers.list catalog (emulator-provided, not stored
// state). Values are int64 bytes carried as strings.
var tierTable = []Tier{
	{
		Kind:      kindTier,
		Tier:      "shared-micro",
		RAM:       "1073741824",
		DiskQuota: "1073741824",
		Region:    []string{regionUsEast1, regionUsWest1, regionEuropeWest},
	},
	{
		Kind:      kindTier,
		Tier:      "db-g1-small",
		RAM:       "1610612736",
		DiskQuota: "5368709120",
		Region:    []string{regionUsEast1, regionUsWest1, regionEuropeWest, regionAsiaEast1},
	},
	{
		Kind:      kindTier,
		Tier:      "db-g1-medium",
		RAM:       "3221225472",
		DiskQuota: "10737418240",
		Region:    []string{regionUsEast1, regionUsWest1, regionEuropeWest, regionAsiaEast1},
	},
	{
		Kind:      kindTier,
		Tier:      "db-g1-large",
		RAM:       "6442450944",
		DiskQuota: "21474836480",
		Region:    []string{regionUsEast1, regionUsWest1, regionEuropeWest, regionAsiaEast1, "europe-west3"},
	},
	{
		Kind:      kindTier,
		Tier:      "db-g1-xlarge",
		RAM:       "12884901888",
		DiskQuota: "42949672960",
		Region:    []string{regionUsEast1, regionUsWest1, regionEuropeWest, regionAsiaEast1, "europe-west3"},
	},
	{
		Kind:      kindTier,
		Tier:      "db-custom-1-3840",
		RAM:       "4026531840",
		DiskQuota: "32212254720",
		Region:    []string{regionUsEast1, regionUsWest1, regionEuropeWest, regionAsiaEast1},
	},
	{
		Kind:      kindTier,
		Tier:      "db-custom-4-15360",
		RAM:       "16106127360",
		DiskQuota: "107374182400",
		Region:    []string{regionUsEast1, regionUsWest1, regionEuropeWest, regionAsiaEast1},
	},
}

// handleTiers serves tiers.list at /sql/v1beta4/projects/{p}/tiers.
func (s *Service) handleTiers(w http.ResponseWriter, r *http.Request, _ string) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Kind  string `json:"kind"`
		Items []Tier `json:"items"`
	}{Kind: "sql#tiersList", Items: tierTable})
}
