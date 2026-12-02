package pubsub

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/GuitarWag/gcp-local/internal/state"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Schema revisions are 8 random characters drawn from abcdef1234567890.
const revisionIDAlphabet = "abcdef1234567890"

const (
	// SchemaTypeProtocolBuffer is the only protobuf schema type accepted.
	SchemaTypeProtocolBuffer = "PROTOCOL_BUFFER"
	// SchemaTypeAvro is the only AVRO schema type accepted.
	SchemaTypeAvro = "AVRO"
)

// SchemaView selects which resource fields a get/list returns.
type SchemaView string

const (
	SchemaViewBasic SchemaView = "BASIC"
	SchemaViewFull  SchemaView = "FULL"
)

var (
	// ErrSchemaNotFound is returned when a schema or a revision does not exist.
	ErrSchemaNotFound = errors.New("schema not found")
	// ErrSchemaInvalidArgument is returned for malformed schema requests.
	ErrSchemaInvalidArgument = errors.New("invalid argument")
)

func schemaNotFound(name string) error {
	return fmt.Errorf("%w: %s", ErrSchemaNotFound, name)
}

func schemaAlreadyExists(name string) error {
	return fmt.Errorf("%w: %s", ErrAlreadyExists, name)
}

func schemaInvalidArgument(reason string) error {
	return fmt.Errorf("%w: %s", ErrSchemaInvalidArgument, reason)
}

// schemaError maps core schema errors onto gRPC status codes.
func schemaError(err error) error {
	switch {
	case errors.Is(err, ErrSchemaNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, ErrAlreadyExists):
		return status.Error(codes.AlreadyExists, err.Error())
	case errors.Is(err, ErrSchemaInvalidArgument):
		return status.Error(codes.InvalidArgument, err.Error())
	}
	return status.Error(codes.Internal, err.Error())
}

// schemaResource is the plain-struct result of the core schema methods.
type schemaResource struct {
	Name               string `json:"name"`
	Type               string `json:"type"`
	RevisionID         string `json:"revisionId,omitempty"`
	Definition         string `json:"definition,omitempty"`
	RevisionCreateTime string `json:"revisionCreateTime,omitempty"`
}

// schemaInput is an ad-hoc schema used by validateMessage.
type schemaInput struct {
	Type       string
	Definition string
}

func splitSchemaName(name string) (schemaName string, revisionID string) {
	if idx := strings.LastIndex(name, "@"); idx >= 0 {
		return name[:idx], name[idx+1:]
	}
	return name, ""
}

// revNameWithID joins a schema name and a separate revision_id field into
// the "name@revisionId" form the core methods take.
func revNameWithID(name, revID string) (string, error) {
	if strings.Contains(name, "@") {
		return name, nil
	}
	if revID == "" {
		return "", status.Error(codes.InvalidArgument, "revision_id required")
	}
	return name + "@" + revID, nil
}

func validateSchemaType(schemaType string) error {
	if schemaType != SchemaTypeProtocolBuffer && schemaType != SchemaTypeAvro {
		return schemaInvalidArgument("unsupported schema type: " + schemaType)
	}
	return nil
}

func validateSchemaDefinition(definition string) error {
	if strings.TrimSpace(definition) == "" {
		return schemaInvalidArgument("definition must not be empty")
	}
	return nil
}

func newRevisionID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	for i := range buf {
		buf[i] = revisionIDAlphabet[buf[i]%byte(len(revisionIDAlphabet))]
	}
	return string(buf), nil
}

// fullSchemaName resolves the schema resource name from the request parent
// and schema id. A schema id that already carries the full
// "projects/{p}/schemas/{id}" form is used verbatim: the @google-cloud
// TypeScript SDK sends that form from its high-level schema.create.
func fullSchemaName(parent, schemaID string) (string, error) {
	schemaID = strings.TrimSpace(schemaID)
	if strings.HasPrefix(schemaID, "projects/") && strings.Contains(schemaID, "/schemas/") {
		return schemaID, nil
	}
	if strings.Contains(schemaID, "/") {
		return "", schemaInvalidArgument("invalid schema id: " + schemaID)
	}
	if strings.TrimSpace(parent) == "" {
		return "", schemaInvalidArgument("parent is required")
	}
	return parent + "/schemas/" + schemaID, nil
}

// newSchemaID generates an id for a create request that omits schemaId.
func newSchemaID() (string, error) {
	id, err := newRevisionID()
	if err != nil {
		return "", err
	}
	return "schema-" + id, nil
}

func newRevision(schemaType, definition string) (schemaRevision, error) {
	id, err := newRevisionID()
	if err != nil {
		return schemaRevision{}, err
	}
	return schemaRevision{
		RevisionID:         id,
		Type:               schemaType,
		Definition:         definition,
		RevisionCreateTime: time.Now().UTC().Truncate(time.Second).Format(time.RFC3339),
	}, nil
}

func headRevision(blob *schemaBlob) *schemaRevision {
	if len(blob.Revisions) == 0 {
		return nil
	}
	return &blob.Revisions[len(blob.Revisions)-1]
}

func findRevision(blob *schemaBlob, revisionID string) *schemaRevision {
	for i := range blob.Revisions {
		if blob.Revisions[i].RevisionID == revisionID {
			return &blob.Revisions[i]
		}
	}
	return nil
}

func resourceFromRevision(blob *schemaBlob, rev *schemaRevision, view SchemaView) *schemaResource {
	r := &schemaResource{Name: blob.Name}
	if rev == nil {
		return r
	}
	r.Type = rev.Type
	r.RevisionID = rev.RevisionID
	r.RevisionCreateTime = rev.RevisionCreateTime
	r.Definition = rev.Definition
	if normalizeView(view, SchemaViewFull) == SchemaViewBasic {
		r.Definition = ""
	}
	return r
}

func normalizeView(view SchemaView, def SchemaView) SchemaView {
	if view == "" {
		return def
	}
	return view
}

func decodeBlob(data []byte) (*schemaBlob, error) {
	var blob schemaBlob
	if err := json.Unmarshal(data, &blob); err != nil {
		return nil, fmt.Errorf("decode schema blob: %w", err)
	}
	return &blob, nil
}

func (s *Service) loadSchema(name string) (*schemaBlob, error) {
	data, err := s.store.Get(nsSchemas, name)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return nil, schemaNotFound(name)
		}
		return nil, err
	}
	return decodeBlob(data)
}

func (s *Service) storeSchema(blob *schemaBlob) error {
	data, err := json.Marshal(blob)
	if err != nil {
		return err
	}
	return s.store.Put(nsSchemas, blob.Name, data)
}

// createSchema stores a new schema with one head revision.
func (s *Service) createSchema(name, schemaType, definition string) (*schemaResource, error) {
	schemaName, revisionID := splitSchemaName(name)
	if revisionID != "" {
		return nil, schemaInvalidArgument("create takes a schema name, not a revision")
	}
	if err := validateSchemaType(schemaType); err != nil {
		return nil, err
	}
	if err := validateSchemaDefinition(definition); err != nil {
		return nil, err
	}
	if _, err := s.store.Get(nsSchemas, schemaName); err == nil {
		return nil, schemaAlreadyExists(schemaName)
	} else if !errors.Is(err, state.ErrNotFound) {
		return nil, err
	}
	rev, err := newRevision(schemaType, definition)
	if err != nil {
		return nil, err
	}
	blob := &schemaBlob{
		Name:      schemaName,
		Type:      schemaType,
		Revisions: []schemaRevision{rev},
	}
	if err := s.storeSchema(blob); err != nil {
		return nil, err
	}
	return resourceFromRevision(blob, headRevision(blob), SchemaViewFull), nil
}

// getSchema returns the head revision or, when name is
// "projects/{p}/schemas/{id}@{revisionId}", the named revision.
func (s *Service) getSchema(name string, view SchemaView) (*schemaResource, error) {
	schemaName, revisionID := splitSchemaName(name)
	blob, err := s.loadSchema(schemaName)
	if err != nil {
		return nil, err
	}
	var rev *schemaRevision
	if revisionID == "" {
		rev = headRevision(blob)
	} else {
		rev = findRevision(blob, revisionID)
		if rev == nil {
			return nil, schemaNotFound(name)
		}
	}
	if rev == nil {
		return nil, schemaNotFound(schemaName)
	}
	return resourceFromRevision(blob, rev, normalizeView(view, SchemaViewFull)), nil
}

// listSchemas returns one entry per schema in the named project, sorted by name.
func (s *Service) listSchemas(project string, view SchemaView) ([]*schemaResource, error) {
	all, err := s.store.List(nsSchemas, "projects/"+project+"/schemas/")
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(all))
	for name := range all {
		names = append(names, name)
	}
	sort.Strings(names)
	v := normalizeView(view, SchemaViewBasic)
	out := make([]*schemaResource, 0, len(names))
	for _, name := range names {
		blob, err := decodeBlob(all[name])
		if err != nil {
			return nil, err
		}
		out = append(out, resourceFromRevision(blob, headRevision(blob), v))
	}
	return out, nil
}

// listSchemaRevisions returns one schemaResource per revision of the named
// schema, newest first (head first).
func (s *Service) listSchemaRevisions(name string, view SchemaView) ([]*schemaResource, error) {
	schemaName, revisionID := splitSchemaName(name)
	if revisionID != "" {
		return nil, schemaInvalidArgument("listRevisions takes a schema name, not a revision")
	}
	blob, err := s.loadSchema(schemaName)
	if err != nil {
		return nil, err
	}
	v := normalizeView(view, SchemaViewBasic)
	out := make([]*schemaResource, 0, len(blob.Revisions))
	for i := len(blob.Revisions) - 1; i >= 0; i-- {
		rev := blob.Revisions[i]
		out = append(out, resourceFromRevision(blob, &rev, v))
	}
	return out, nil
}

// commitSchema appends a new head revision from {type, definition}.
func (s *Service) commitSchema(name, schemaType, definition string) (*schemaResource, error) {
	schemaName, revisionID := splitSchemaName(name)
	if revisionID != "" {
		return nil, schemaInvalidArgument("commit takes a schema name, not a revision")
	}
	if err := validateSchemaType(schemaType); err != nil {
		return nil, err
	}
	if err := validateSchemaDefinition(definition); err != nil {
		return nil, err
	}
	blob, err := s.loadSchema(schemaName)
	if err != nil {
		return nil, err
	}
	rev, err := newRevision(schemaType, definition)
	if err != nil {
		return nil, err
	}
	blob.Revisions = append(blob.Revisions, rev)
	blob.Type = rev.Type
	if err := s.storeSchema(blob); err != nil {
		return nil, err
	}
	return resourceFromRevision(blob, headRevision(blob), SchemaViewFull), nil
}

// rollbackSchema copies the revision named by "name@revisionId" into a new
// revision with a fresh id and timestamp, and makes it head.
func (s *Service) rollbackSchema(name string) (*schemaResource, error) {
	schemaName, revisionID := splitSchemaName(name)
	if revisionID == "" {
		return nil, schemaInvalidArgument("rollback requires @revisionId")
	}
	blob, err := s.loadSchema(schemaName)
	if err != nil {
		return nil, err
	}
	src := findRevision(blob, revisionID)
	if src == nil {
		return nil, schemaNotFound(name)
	}
	id, err := newRevisionID()
	if err != nil {
		return nil, err
	}
	blob.Revisions = append(blob.Revisions, schemaRevision{
		RevisionID:         id,
		Type:               src.Type,
		Definition:         src.Definition,
		RevisionCreateTime: time.Now().UTC().Truncate(time.Second).Format(time.RFC3339),
	})
	blob.Type = src.Type
	if err := s.storeSchema(blob); err != nil {
		return nil, err
	}
	return resourceFromRevision(blob, headRevision(blob), SchemaViewFull), nil
}

// deleteSchemaRevision removes one revision and recomputes the head.
func (s *Service) deleteSchemaRevision(name string) error {
	schemaName, revisionID := splitSchemaName(name)
	if revisionID == "" {
		return schemaInvalidArgument("deleteRevision requires @revisionId")
	}
	blob, err := s.loadSchema(schemaName)
	if err != nil {
		return err
	}
	idx := -1
	for i := range blob.Revisions {
		if blob.Revisions[i].RevisionID == revisionID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return schemaNotFound(name)
	}
	if len(blob.Revisions) == 1 {
		return schemaInvalidArgument("cannot delete the only revision")
	}
	blob.Revisions = append(blob.Revisions[:idx], blob.Revisions[idx+1:]...)
	blob.Type = headRevision(blob).Type
	return s.storeSchema(blob)
}

// deleteSchema removes the schema blob and all of its revisions.
func (s *Service) deleteSchema(name string) error {
	schemaName, revisionID := splitSchemaName(name)
	if revisionID != "" {
		return schemaInvalidArgument("delete takes a schema name, not a revision")
	}
	if _, err := s.store.Get(nsSchemas, schemaName); err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return schemaNotFound(schemaName)
		}
		return err
	}
	return s.store.Delete(nsSchemas, schemaName)
}

// validateSchema is a stateless shallow check: the type is known and the
// definition is non-empty. It returns no result on success.
func (s *Service) validateSchema(schemaType, definition string) error {
	if err := validateSchemaType(schemaType); err != nil {
		return err
	}
	return validateSchemaDefinition(definition)
}

// validateMessage validates a message against either the stored schema named
// by name or an ad-hoc schema. Validation is stateless and shallow.
func (s *Service) validateMessage(name string, adhoc *schemaInput) error {
	hasName := strings.TrimSpace(name) != ""
	hasAdhoc := adhoc != nil && (strings.TrimSpace(adhoc.Type) != "" || strings.TrimSpace(adhoc.Definition) != "")
	if !hasName && !hasAdhoc {
		return schemaInvalidArgument("validateMessage requires a name or a schema")
	}
	if hasName && hasAdhoc {
		return schemaInvalidArgument("validateMessage accepts a name or a schema, not both")
	}
	if hasAdhoc {
		return s.validateSchema(adhoc.Type, adhoc.Definition)
	}
	schemaName, _ := splitSchemaName(name)
	blob, err := s.loadSchema(schemaName)
	if err != nil {
		return err
	}
	rev := headRevision(blob)
	if rev == nil {
		return schemaNotFound(schemaName)
	}
	if err := validateSchemaType(rev.Type); err != nil {
		return err
	}
	return validateSchemaDefinition(rev.Definition)
}
