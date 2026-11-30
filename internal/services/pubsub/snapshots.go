package pubsub

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---- Snapshots ----

// createSnapshotAuto creates a snapshot, generating a snap-<n> name when
// none is given and retrying past a collision with an explicit snap-<n>
// name (the next number is free). An explicit duplicate name fails.
func (s *Service) createSnapshotAuto(sub, name string, labels map[string]string) (snapshotResource, error) {
	generated := name == ""
	if generated {
		name = fmt.Sprintf("projects/%s/snapshots/snap-%d", subProject(sub), s.snapSeq.Add(1))
	}
	for {
		snap, err := s.createSnapshot(name, sub, labels)
		if err == nil {
			return snap, nil
		}
		if errors.Is(err, ErrAlreadyExists) && generated {
			name = fmt.Sprintf("projects/%s/snapshots/snap-%d", subProject(sub), s.snapSeq.Add(1))
			continue
		}
		return snapshotResource{}, err
	}
}

// snapshotRecord persists the full snapshot state. snapshotResource tags
// subscription, offset and createdAt as json:"-" so the wire body stays
// narrow; this wrapper keeps them in the store instead.
type snapshotRecord struct {
	snapshotResource
	Subscription string    `json:"subscription"`
	Offset       uint64    `json:"offset"`
	CreatedAt    time.Time `json:"createdAt"`
}

func (s *Service) putSnapshot(rec snapshotRecord) error {
	data, _ := json.Marshal(rec)
	return s.store.Put(nsSnapshots, rec.Name, data)
}

func (s *Service) loadSnapshot(name string) (snapshotRecord, error) {
	data, err := s.store.Get(nsSnapshots, name)
	if err != nil {
		return snapshotRecord{}, ErrSnapshotMissing
	}
	var rec snapshotRecord
	if json.Unmarshal(data, &rec) != nil {
		return snapshotRecord{}, ErrSnapshotMissing
	}
	return rec, nil
}

// CreateSnapshot captures the subscription's current sequence counter as the
// offset. ExpireTime is stored and echoed but never enforced.
func (s *Service) createSnapshot(name, subName string, labels map[string]string) (snapshotResource, error) {
	sub, err := s.getSubscription(subName)
	if err != nil {
		return snapshotResource{}, ErrSubMissing
	}
	if name == "" {
		return snapshotResource{}, ErrInvalidMask
	}
	if _, err := s.loadSnapshot(name); err == nil {
		return snapshotResource{}, ErrAlreadyExists
	}
	s.mu.Lock()
	offset := s.subSeq[subName]
	s.mu.Unlock()
	rec := snapshotRecord{
		snapshotResource: snapshotResource{
			Name:       name,
			Topic:      sub.Topic,
			ExpireTime: time.Now().UTC().Add(time.Hour),
			Labels:     labels,
		},
		Subscription: subName,
		Offset:       offset,
		CreatedAt:    time.Now().UTC(),
	}
	if err := s.putSnapshot(rec); err != nil {
		return snapshotResource{}, err
	}
	return rec.snapshotResource, nil
}

func (s *Service) getSnapshot(name string) (snapshotResource, error) {
	rec, err := s.loadSnapshot(name)
	if err != nil {
		return snapshotResource{}, err
	}
	return rec.snapshotResource, nil
}

func (s *Service) listSnapshots(projectPrefix string) ([]snapshotResource, error) {
	all, err := s.store.List(nsSnapshots, projectPrefix)
	if err != nil {
		return nil, err
	}
	out := make([]snapshotResource, 0, len(all))
	for _, v := range all {
		var rec snapshotRecord
		if json.Unmarshal(v, &rec) != nil {
			continue
		}
		out = append(out, rec.snapshotResource)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// UpdateSnapshot mutates only labels. Any other path, and an empty mask,
// is rejected the same way UpdateSubscription rejects them.
func (s *Service) updateSnapshot(name string, mask []string, labels map[string]string) (snapshotResource, error) {
	rec, err := s.loadSnapshot(name)
	if err != nil {
		return snapshotResource{}, err
	}
	if len(mask) != 1 || mask[0] != fieldLabels {
		return snapshotResource{}, ErrInvalidMask
	}
	rec.Labels = labels
	if err := s.putSnapshot(rec); err != nil {
		return snapshotResource{}, err
	}
	return rec.snapshotResource, nil
}

func (s *Service) DeleteSnapshot(name string) error {
	if err := s.store.Delete(nsSnapshots, name); err != nil {
		return ErrSnapshotMissing
	}
	return nil
}

// snapshotJSON maps the wire fields of a snapshot onto the REST shape.
func snapshotJSON(snap snapshotResource) map[string]any {
	out := map[string]any{
		fieldName:  snap.Name,
		fieldTopic: snap.Topic,
	}
	if !snap.ExpireTime.IsZero() {
		out["expireTime"] = snap.ExpireTime.Format(time.RFC3339Nano)
	}
	if len(snap.Labels) > 0 {
		out[fieldLabels] = snap.Labels
	}
	return out
}

func (s *Service) handleSnapshots(w http.ResponseWriter, r *http.Request, project, name, action string) {
	if action != "" {
		s.writeErr(w, http.StatusNotFound, "unknown action: "+action)
		return
	}
	// The bare collection route is GET-only; per-snapshot routes carry the ID.
	if name == "" {
		if r.Method != http.MethodGet {
			s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.snapshotList(w, r, project)
		return
	}
	// REST paths carry the bare snapshot ID; the store keys on the full
	// resource name so REST and gRPC see the same snapshots.
	full := fmt.Sprintf("projects/%s/snapshots/%s", project, name)
	switch r.Method {
	case http.MethodPut:
		s.snapshotCreate(w, r, full)
	case http.MethodGet:
		s.snapshotGet(w, r, full)
	case http.MethodDelete:
		s.snapshotDelete(w, r, full)
	case http.MethodPatch:
		s.snapshotUpdate(w, r, full)
	default:
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Service) snapshotCreate(w http.ResponseWriter, r *http.Request, full string) {
	var body struct {
		Subscription string            `json:"subscription"`
		Labels       map[string]string `json:"labels"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	snap, err := s.createSnapshot(full, body.Subscription, body.Labels)
	if err != nil {
		s.writeSnapshotErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, snapshotJSON(snap))
}

func (s *Service) snapshotGet(w http.ResponseWriter, _ *http.Request, name string) {
	snap, err := s.getSnapshot(name)
	if err != nil {
		s.writeSnapshotErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, snapshotJSON(snap))
}

func (s *Service) snapshotList(w http.ResponseWriter, r *http.Request, project string) {
	pageSize := 50
	if v := r.URL.Query().Get("pageSize"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 1000 {
			s.writeErr(w, http.StatusBadRequest, fmt.Sprintf("Invalid pageSize: %q.", v))
			return
		}
		if n > 0 {
			pageSize = n
		}
	}
	offset := 0
	if v := r.URL.Query().Get("pageToken"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			s.writeErr(w, http.StatusBadRequest, fmt.Sprintf("Invalid pageToken: %q.", v))
			return
		}
		offset = n
	}
	snaps, err := s.listSnapshots("projects/" + project + "/snapshots/")
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if offset > len(snaps) {
		s.writeErr(w, http.StatusBadRequest, fmt.Sprintf("Invalid pageToken: %q.", r.URL.Query().Get("pageToken")))
		return
	}
	page := []map[string]any{}
	next := ""
	if offset < len(snaps) {
		end := min(offset+pageSize, len(snaps))
		for _, snap := range snaps[offset:end] {
			page = append(page, snapshotJSON(snap))
		}
		if end < len(snaps) {
			next = strconv.Itoa(end)
		}
	}
	resp := map[string]any{fieldSnapshots: page}
	if next != "" {
		resp["nextPageToken"] = next
	}
	s.writeJSON(w, http.StatusOK, resp)
}

func (s *Service) snapshotUpdate(w http.ResponseWriter, r *http.Request, name string) {
	var body struct {
		Snapshot struct {
			Name   string            `json:"name"`
			Labels map[string]string `json:"labels"`
		} `json:"snapshot"`
		UpdateMask string `json:"updateMask"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	mask := []string{}
	if body.UpdateMask != "" {
		mask = strings.Split(body.UpdateMask, ",")
	}
	snap, err := s.updateSnapshot(name, mask, body.Snapshot.Labels)
	if err != nil {
		s.writeSnapshotErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, snapshotJSON(snap))
}

func (s *Service) snapshotDelete(w http.ResponseWriter, _ *http.Request, name string) {
	if err := s.DeleteSnapshot(name); err != nil {
		s.writeSnapshotErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeSnapshotErr maps pure-Go errors onto GCP-style REST bodies.
func (s *Service) writeSnapshotErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrSnapshotMissing):
		s.writeErr(w, http.StatusNotFound, "snapshot not found")
	case errors.Is(err, ErrSubMissing):
		s.writeErr(w, http.StatusNotFound, "subscription not found")
	case errors.Is(err, ErrAlreadyExists):
		s.writeErr(w, http.StatusConflict, "snapshot already exists")
	case errors.Is(err, ErrInvalidMask):
		s.writeErr(w, http.StatusBadRequest, "invalid field mask")
	default:
		s.writeErr(w, http.StatusInternalServerError, err.Error())
	}
}
