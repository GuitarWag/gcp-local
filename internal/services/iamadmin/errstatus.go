package iamadmin

import "net/http"

// GCP error status strings for the custom-roles and disable/enable
// surfaces, per the spec error table. Tests match them literally.
const (
	statusInvalidArgument    = "INVALID_ARGUMENT"
	statusNotFound           = "NOT_FOUND"
	statusPermissionDenied   = "PERMISSION_DENIED"
	statusAlreadyExists      = "ALREADY_EXISTS"
	statusFailedPrecondition = "FAILED_PRECONDITION"
	statusAborted            = "ABORTED"
)

// writeErrStatus writes a GCP-style error with the gRPC status string,
// the shape real SDKs switch on.
func (s *Service) writeErrStatus(w http.ResponseWriter, code int, status, msg string) {
	s.writeJSON(w, code, map[string]any{
		"error": map[string]any{"code": code, "message": msg, "status": status},
	})
}
