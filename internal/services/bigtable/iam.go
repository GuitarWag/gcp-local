package bigtable

import (
	"context"
	"strings"

	iampb "cloud.google.com/go/iam/apiv1/iampb"
	"google.golang.org/genproto/googleapis/type/expr"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/GuitarWag/gcp-local/internal/iam"
)

// ---- IAM (gRPC admin) -------------------------------------------------------
//
// GetIamPolicy / SetIamPolicy / TestIamPermissions on table and backup
// resources, stored through the shared internal/iam store (namespace
// iam/policies) and keyed by the full resource name. Policies are plain
// data here: no permission enforcement, and the update mask is accepted
// and ignored.

// validateIAMResource reports whether resource names an existing table or
// backup of this emulator. Anything else is INVALID_ARGUMENT. A resource
// that parses as a table or backup but is missing reports NOT_FOUND.
func (s *Service) validateIAMResource(resource string) error {
	switch {
	case strings.Contains(resource, "/tables/"):
		_, err := s.loadTable(resource)
		return err
	case strings.Contains(resource, "/backups/"):
		_, err := s.loadBackup(resource)
		return err
	default:
		return errInvalidArgument("resource %q must name a table or backup", resource)
	}
}

// cleanupPolicy best-effort deletes the IAM policy for a resource that has
// just been deleted, so a recreated resource starts with an empty policy.
func (s *Service) cleanupPolicy(resource string) {
	_ = s.iam.Delete(resource)
}

// GetIamPolicy returns the stored policy for the named table or backup.
func (a *adminServer) GetIamPolicy(_ context.Context, req *iampb.GetIamPolicyRequest) (*iampb.Policy, error) {
	resource := req.GetResource()
	if err := a.svc.validateIAMResource(resource); err != nil {
		return nil, err
	}
	p, err := a.svc.iam.Get(resource)
	if err != nil {
		return nil, statusErrorf(codes.Internal, "read policy: %v", err)
	}
	return iamPolicyToProto(p)
}

// SetIamPolicy replaces the policy for the named table or backup. The
// update mask is accepted and ignored: the stored policy is always the
// full request policy.
func (a *adminServer) SetIamPolicy(_ context.Context, req *iampb.SetIamPolicyRequest) (*iampb.Policy, error) {
	resource := req.GetResource()
	if err := a.svc.validateIAMResource(resource); err != nil {
		return nil, err
	}
	p, err := iamPolicyFromRequest(req.GetPolicy())
	if err != nil {
		return nil, err
	}
	stored, err := a.svc.iam.Set(resource, p)
	if err != nil {
		return nil, statusErrorf(codes.Internal, "persist policy: %v", err)
	}
	return iamPolicyToProto(stored)
}

// TestIamPermissions echoes the requested permissions back. The real
// service filters to what the caller can actually do; the emulator has no
// notion of a caller, so everything is granted (same lie as the REST path).
func (a *adminServer) TestIamPermissions(_ context.Context, req *iampb.TestIamPermissionsRequest) (*iampb.TestIamPermissionsResponse, error) {
	resource := req.GetResource()
	if err := a.svc.validateIAMResource(resource); err != nil {
		return nil, err
	}
	perms := req.GetPermissions()
	if perms == nil {
		perms = []string{}
	}
	return &iampb.TestIamPermissionsResponse{Permissions: perms}, nil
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
			return nil, statusErrorf(codes.Internal, "corrupt stored condition: %v", err)
		}
		out.Condition = &e
	}
	return out, nil
}
