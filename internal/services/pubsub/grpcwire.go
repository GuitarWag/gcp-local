package pubsub

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
)

// snapStatus maps pure-Go errors onto gRPC statuses. The messages match
// the REST layer so both surfaces report the same strings.
func snapStatus(err error) error {
	switch {
	case errors.Is(err, ErrTopicMissing):
		return status.Error(codes.NotFound, "topic not found")
	case errors.Is(err, ErrSubMissing):
		return status.Error(codes.NotFound, "subscription not found")
	case errors.Is(err, ErrSnapshotMissing):
		return status.Error(codes.NotFound, "snapshot not found")
	case errors.Is(err, ErrAlreadyExists):
		return status.Error(codes.AlreadyExists, "snapshot already exists")
	case errors.Is(err, ErrInvalidMask), errors.Is(err, ErrInvalidArgument):
		return status.Error(codes.InvalidArgument, "invalid field mask")
	case errors.Is(err, ErrAlreadyDetached):
		return status.Error(codes.FailedPrecondition, "subscription already detached")
	default:
		return status.Error(codes.Internal, err.Error())
	}
}

// grpcPage applies the REST paging rules to an already-sorted slice: unset
// pageSize means 50; a negative or >1000 pageSize, an invalid or negative
// token, or a token past the end is INVALID_ARGUMENT; a token exactly at the
// end yields an empty page with no token; otherwise the next page token is
// the integer offset of the next page.
func grpcPage[T any](items []T, pageSize int32, token string) ([]T, string, error) {
	if pageSize < 0 || pageSize > 1000 {
		return nil, "", status.Error(codes.InvalidArgument, "invalid pageSize")
	}
	size := 50
	if pageSize > 0 {
		size = int(pageSize)
	}
	offset := 0
	if token != "" {
		n, err := strconv.Atoi(token)
		if err != nil || n < 0 {
			return nil, "", status.Error(codes.InvalidArgument, "invalid pageToken")
		}
		offset = n
	}
	if offset > len(items) {
		return nil, "", status.Error(codes.InvalidArgument, "invalid pageToken")
	}
	page := make([]T, 0, len(items))
	next := ""
	if offset < len(items) {
		end := min(offset+size, len(items))
		page = items[offset:end]
		if end < len(items) {
			next = strconv.Itoa(end)
		}
	}
	return page, next, nil
}

// pagedPB pages an already-sorted resource slice and maps each entry onto
// its PB wire form; it is shared by the resource-list RPC handlers.
func pagedPB[T any, R any](items []T, pageSize int32, token string, mapPB func(T) R) ([]R, string, error) {
	page, next, err := grpcPage(items, pageSize, token)
	if err != nil {
		return nil, "", err
	}
	out := make([]R, 0, len(page))
	for _, it := range page {
		out = append(out, mapPB(it))
	}
	return out, next, nil
}

// durationString renders a proto duration as the google.duration form the
// store keeps ("604800s").
func durationString(d *durationpb.Duration) string {
	if d == nil {
		return ""
	}
	if d.GetNanos() == 0 {
		return fmt.Sprintf("%ds", d.GetSeconds())
	}
	return fmt.Sprintf("%d.%09ds", d.GetSeconds(), d.GetNanos())
}

// durationPB parses a stored google.duration string back into a proto
// duration. It returns nil for an empty or unparseable value.
func durationPB(s string) *durationpb.Duration {
	if s == "" {
		return nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return nil
	}
	return durationpb.New(d)
}

// subProject extracts the project id from a full resource name
// ("projects/{project}/...").
func subProject(name string) string {
	parts := strings.Split(name, "/")
	if len(parts) >= 2 {
		return parts[1]
	}
	return ""
}
