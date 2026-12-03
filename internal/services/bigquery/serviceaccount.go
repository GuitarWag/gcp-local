package bigquery

import "net/http"

// getServiceAccount answers GET /bigquery/v2/projects/{p}/serviceAccount.
// The returned email reuses the storage hmac convention.
func (s *Service) getServiceAccount(w http.ResponseWriter, r *http.Request, project string) {
	if r.Method != http.MethodGet {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		kindKey: "bigquery#getServiceAccountResponse",
		"email": "gcp-local@" + project + ".iam.gserviceaccount.com",
	})
}
