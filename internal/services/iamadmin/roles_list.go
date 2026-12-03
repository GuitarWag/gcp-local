package iamadmin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
)

func parsePageSize(raw string, defaultSize, maxSize int) (int, error) {
	if raw == "" {
		return defaultSize, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("pageSize must be a positive integer")
	}
	if n > maxSize {
		n = maxSize
	}
	return n, nil
}

func (s *Service) listRoles(w http.ResponseWriter, r *http.Request, project string) {
	prefix := fmt.Sprintf("projects/%s/roles/", project)
	all, err := s.store.List(NamespaceRoles, prefix)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	recs := make([]*roleRecord, 0, len(all))
	for _, v := range all {
		var rec roleRecord
		if json.Unmarshal(v, &rec) != nil {
			continue
		}
		recs = append(recs, &rec)
	}
	if r.URL.Query().Get("showDeleted") != "true" {
		var filtered []*roleRecord
		for _, rec := range recs {
			if !rec.Deleted {
				filtered = append(filtered, rec)
			}
		}
		recs = filtered
	}
	sort.Slice(recs, func(i, j int) bool {
		return roleIDFromName(recs[i].Name) < roleIDFromName(recs[j].Name)
	})
	pageSize, err := parsePageSize(r.URL.Query().Get("pageSize"), 300, 1000)
	if err != nil {
		s.writeErrStatus(w, http.StatusBadRequest, statusInvalidArgument, err.Error())
		return
	}
	cursor := r.URL.Query().Get("pageToken")
	if cursor != "" {
		var kept []*roleRecord
		for _, rec := range recs {
			if roleIDFromName(rec.Name) > cursor {
				kept = append(kept, rec)
			}
		}
		recs = kept
	}
	total := len(recs)
	page := recs
	if total > pageSize {
		page = page[:pageSize]
	}
	view := r.URL.Query().Get("view")
	out := make([]map[string]any, 0, len(page))
	for _, rec := range page {
		if view == viewFull {
			out = append(out, fullRecordMap(rec))
		} else {
			out = append(out, basicRecordMap(rec))
		}
	}
	resp := map[string]any{segmentRoles: out}
	if len(page) < total && len(page) > 0 {
		resp["nextPageToken"] = roleIDFromName(page[len(page)-1].Name)
	}
	s.writeJSON(w, http.StatusOK, resp)
}
