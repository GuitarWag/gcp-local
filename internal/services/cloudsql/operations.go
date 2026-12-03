package cloudsql

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/state"
)

const nsOperations = "cloudsql/operations"

// operationType values from the real sqladmin v1beta4 enum.
const (
	opTypeCreateDatabase = "CREATE_DATABASE"
	opTypeUpdateDatabase = "UPDATE_DATABASE"
	opTypeDeleteDatabase = "DELETE_DATABASE"
	opTypeBackupVolume   = "BACKUP_VOLUME"
	opTypeDeleteBackup   = "DELETE_BACKUP"
	opTypeCreateUser     = "CREATE_USER"
	opTypeUpdateUser     = "UPDATE_USER"
	opTypeDeleteUser     = "DELETE_USER"
	opTypeRestart        = "RESTART"
	opTypeFailover       = "FAILOVER"
	opTypePromoteReplica = "PROMOTE_REPLICA"
	opTypeStartReplica   = "START_REPLICA"
	opTypeStopReplica    = "STOP_REPLICA"
	opTypeClone          = "CLONE"
	opTypeUnspecified    = "SQL_OPERATION_TYPE_UNSPECIFIED"
)

// Operation is the sqladmin v1beta4 Operation resource. The emulator
// completes every mutation synchronously, so an operation is created DONE
// and is read-only afterwards.
type Operation struct {
	Kind          string `json:"kind"`
	Name          string `json:"name"`
	OperationType string `json:"operationType"`
	Status        string `json:"status"`
	InsertTime    string `json:"insertTime,omitempty"`
	StartTime     string `json:"startTime,omitempty"`
	EndTime       string `json:"endTime,omitempty"`
	TargetID      string `json:"targetId,omitempty"`
	TargetProject string `json:"targetProject,omitempty"`
	TargetLink    string `json:"targetLink,omitempty"`
	User          string `json:"user,omitempty"`
	SelfLink      string `json:"selfLink,omitempty"`
}

func operationKey(project, id string) string {
	return fmt.Sprintf("projects/%s/operations/%s", project, id)
}

// newOperation builds and stores one DONE operation for a completed
// mutation. The id counter and the store put share s.mu with the databases
// and backupRuns mutations.
func (s *Service) newOperation(r *http.Request, project, opType, targetID, targetLink string, now time.Time) Operation {
	stamp := now.Format(time.RFC3339)
	s.mu.Lock()
	s.opSeq++
	id := fmt.Sprintf("op-%d", s.opSeq)
	op := Operation{
		Kind:          "sql#operation",
		Name:          fmt.Sprintf("projects/%s/operations/%s", project, id),
		OperationType: opType,
		Status:        "DONE",
		InsertTime:    stamp,
		StartTime:     stamp,
		EndTime:       stamp,
		TargetID:      targetID,
		TargetProject: project,
		TargetLink:    targetLink,
		User:          "local",
		SelfLink:      fmt.Sprintf("%s://%s/sql/v1beta4/projects/%s/operations/%s", schemeOf(r), r.Host, project, id),
	}
	data, err := json.Marshal(op)
	if err == nil {
		_ = s.store.Put(nsOperations, operationKey(project, id), data)
	}
	s.mu.Unlock()
	return op
}

// handleOperations serves operations.get at /sql/v1beta4/projects/{p}/operations/{op}.
// Real SDK clients pass either the bare id or the full resource name
// projects/{p}/operations/{id} as the {op} segment; the latter produces a
// doubled path, so the id is resolved after the LAST /operations/ boundary.
func (s *Service) handleOperations(w http.ResponseWriter, r *http.Request, project string) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/sql/v1beta4/projects/"+project+"/operations/")
	if rest == "" {
		httpresp.Err(w, http.StatusNotFound, "operation not found")
		return
	}
	id := rest
	if i := strings.LastIndex(rest, "/operations/"); i >= 0 {
		id = rest[i+len("/operations/"):]
	}
	if id == "" || strings.Contains(id, "/") {
		httpresp.Err(w, http.StatusNotFound, "operation not found")
		return
	}
	data, err := s.store.Get(nsOperations, operationKey(project, id))
	if errors.Is(err, state.ErrNotFound) {
		httpresp.Err(w, http.StatusNotFound, fmt.Sprintf("operation %q not found", id))
		return
	}
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "get operation: "+err.Error())
		return
	}
	var op Operation
	if json.Unmarshal(data, &op) != nil {
		httpresp.Err(w, http.StatusInternalServerError, "stored operation is corrupt")
		return
	}
	writeJSON(w, http.StatusOK, op)
}
