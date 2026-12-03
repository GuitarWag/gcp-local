package cloudrun

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// Job record store helpers. Records are keyed by full resource name in the
// jobs namespace. Execution and Task records land with the scheduler in part
// 2.
func (s *Service) loadJob(name string) *jobRecord {
	data, err := s.store.Get(nsJobs, name)
	if err != nil {
		return nil
	}
	var rec jobRecord
	if json.Unmarshal(data, &rec) != nil {
		return nil
	}
	return &rec
}

func (s *Service) storeJob(rec *jobRecord) error {
	data, _ := json.Marshal(rec)
	return s.store.Put(nsJobs, rec.Name, data)
}

// sortedJobsDesc sorts a slice of job records by createTime descending.
func sortedJobsDesc(items []jobRecord) {
	sort.Slice(items, func(i, j int) bool {
		if !items[i].CreateTime.Equal(items[j].CreateTime) {
			return items[i].CreateTime.After(items[j].CreateTime)
		}
		return items[i].Name < items[j].Name
	})
}

// pageOffset parses an opaque page token ("offset:N").
func pageOffset(token string) int {
	if token == "" {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimPrefix(token, "offset:"))
	if err != nil {
		return 0
	}
	return n
}

// nextPage encodes the next page token; empty means no more pages.
func nextPage(offset int) string {
	if offset <= 0 {
		return ""
	}
	return "offset:" + strconv.Itoa(offset)
}
