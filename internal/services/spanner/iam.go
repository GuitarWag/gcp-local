package spanner

// iam.go: google.spanner.database.v1 IAM RPCs on database resources —
// GetIamPolicy / SetIamPolicy / TestIamPermissions. Policies live in the
// shared internal/iam store (namespace iam/policies) keyed by full resource
// name; no permission enforcement happens here, just round-tripping.

import (
	"context"

	iampb "cloud.google.com/go/iam/apiv1/iampb"
	"google.golang.org/genproto/googleapis/type/expr"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/GuitarWag/gcp-local/internal/iam"
)

// GetIamPolicy returns the stored policy for the named database.
func (a *adminServer) GetIamPolicy(_ context.Context, req *iampb.GetIamPolicyRequest) (*iampb.Policy, error) {
	resource := req.GetResource()
	if err := a.validateIAMResource(resource); err != nil {
		return nil, err
	}
	p, err := a.svc.iam.Get(resource)
	if err != nil {
		return nil, errInternal("read policy: %v", err)
	}
	return iamPolicyToProto(p)
}

// SetIamPolicy replaces the policy for the named database. The update mask
// is accepted and ignored: the stored policy is always the full request
// policy.
func (a *adminServer) SetIamPolicy(_ context.Context, req *iampb.SetIamPolicyRequest) (*iampb.Policy, error) {
	resource := req.GetResource()
	if err := a.validateIAMResource(resource); err != nil {
		return nil, err
	}
	p, err := iamPolicyFromRequest(req.GetPolicy())
	if err != nil {
		return nil, err
	}
	stored, err := a.svc.iam.Set(resource, p)
	if err != nil {
		return nil, errInternal("persist policy: %v", err)
	}
	return iamPolicyToProto(stored)
}

// TestIamPermissions echoes the requested permissions back. The real
// service filters to what the caller can actually do; the emulator has no
// notion of a caller, so everything is granted (same lie as the REST path).
func (a *adminServer) TestIamPermissions(_ context.Context, req *iampb.TestIamPermissionsRequest) (*iampb.TestIamPermissionsResponse, error) {
	resource := req.GetResource()
	if err := a.validateIAMResource(resource); err != nil {
		return nil, err
	}
	perms := req.GetPermissions()
	if perms == nil {
		perms = []string{}
	}
	return &iampb.TestIamPermissionsResponse{Permissions: perms}, nil
}

// validateIAMResource reports whether resource names an existing database
// of this emulator. The shape check comes from w1's requireDatabaseName
// helper (schedules.go); existence comes from the engine. Anything that
// parses as a database but is missing reports NOT_FOUND.
func (a *adminServer) validateIAMResource(resource string) error {
	db, err := requireDatabaseName(resource)
	if err != nil {
		return err
	}
	if !a.svc.engine.hasDatabase(db) {
		return errNotFound("Database not found: %s", resource)
	}
	return nil
}

// cleanupPolicy best-effort deletes the IAM policy for a resource that has
// just been deleted, so a recreated resource starts with an empty policy.
func (s *Service) cleanupPolicy(resource string) {
	_ = s.iam.Delete(resource)
}

// iamPolicyFromRequest converts a request policy into the stored shape.
// A binding's condition round-trips as protojson-marshalled *expr.Expr
// into the iam.Binding Condition raw JSON.
func iamPolicyFromRequest(rp *iampb.Policy) (iam.Policy, error) {
	p := iam.Policy{Bindings: []iam.Binding{}}
	if rp == nil {
		return p, nil
	}
	p.Version = rp.GetVersion()
	for _, b := range rp.GetBindings() {
		out := iam.Binding{
			Role:    b.GetRole(),
			Members: append([]string(nil), b.GetMembers()...),
		}
		if c := b.GetCondition(); c != nil {
			raw, err := protojson.Marshal(c)
			if err != nil {
				return iam.Policy{}, errInvalidArgument("condition must be a valid CEL expression: %v", err)
			}
			out.Condition = raw
		}
		p.Bindings = append(p.Bindings, out)
	}
	return p, nil
}

// iamPolicyToProto converts the stored policy back into the wire shape.
// The etag is stored as a string and returned as the byte slice the SDK
// expects.
func iamPolicyToProto(p iam.Policy) (*iampb.Policy, error) {
	out := &iampb.Policy{
		Version:  p.Version,
		Bindings: make([]*iampb.Binding, 0, len(p.Bindings)),
		Etag:     []byte(p.Etag),
	}
	for _, b := range p.Bindings {
		bb, err := iamBindingToProto(b)
		if err != nil {
			return nil, err
		}
		out.Bindings = append(out.Bindings, bb)
	}
	return out, nil
}

func iamBindingToProto(b iam.Binding) (*iampb.Binding, error) {
	out := &iampb.Binding{
		Role:    b.Role,
		Members: append([]string(nil), b.Members...),
	}
	if len(b.Condition) > 0 {
		var e expr.Expr
		if err := protojson.Unmarshal(b.Condition, &e); err != nil {
			return nil, errInternal("corrupt stored condition: %v", err)
		}
		out.Condition = &e
	}
	return out, nil
}
