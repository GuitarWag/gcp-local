package logging

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	pb "cloud.google.com/go/logging/apiv2/loggingpb"
	monitoredres "google.golang.org/genproto/googleapis/api/monitoredres"
	loggingtype "google.golang.org/genproto/googleapis/logging/type"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// RegisterGRPC attaches the logging v2 LoggingServiceV2 gRPC server.
func (s *Service) RegisterGRPC(g *grpc.Server) {
	pb.RegisterLoggingServiceV2Server(g, &grpcServer{svc: s})
}

type grpcServer struct {
	pb.UnimplementedLoggingServiceV2Server
	svc *Service
}

func (s *grpcServer) WriteLogEntries(_ context.Context, req *pb.WriteLogEntriesRequest) (*pb.WriteLogEntriesResponse, error) {
	for _, entry := range req.GetEntries() {
		s.svc.storeEntry(entryToStored(entry, req))
	}
	return &pb.WriteLogEntriesResponse{}, nil
}

func (s *grpcServer) ListLogEntries(_ context.Context, req *pb.ListLogEntriesRequest) (*pb.ListLogEntriesResponse, error) {
	orderBy := strings.ToLower(strings.TrimSpace(req.GetOrderBy()))
	if orderBy != "" && orderBy != "timestamp asc" && orderBy != "timestamp desc" {
		return nil, status.Error(codes.InvalidArgument, "unsupported orderBy: "+req.GetOrderBy())
	}

	entries, err := s.svc.collectEntries(listRequest{
		ResourceNames: req.GetResourceNames(),
		Filter:        req.GetFilter(),
	})
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	// The default and "timestamp desc" both return newest-first.
	if orderBy == "timestamp asc" {
		sort.Slice(entries, func(i, j int) bool { return entries[i].Timestamp.Before(entries[j].Timestamp) })
	} else {
		sort.Slice(entries, func(i, j int) bool { return entries[i].Timestamp.After(entries[j].Timestamp) })
	}

	offset := 0
	if tok := req.GetPageToken(); tok != "" {
		n, err := strconv.Atoi(tok)
		if err != nil || n < 0 {
			return nil, status.Error(codes.InvalidArgument, "invalid page token")
		}
		offset = n
	}
	if offset > len(entries) {
		offset = len(entries)
	}
	page := entries[offset:]
	var nextPageToken string
	if pageSize := req.GetPageSize(); pageSize > 0 && len(page) > int(pageSize) {
		page = page[:int(pageSize)]
		nextPageToken = strconv.Itoa(offset + int(pageSize))
	}

	out := &pb.ListLogEntriesResponse{
		Entries:       make([]*pb.LogEntry, 0, len(page)),
		NextPageToken: nextPageToken,
	}
	for _, e := range page {
		out.Entries = append(out.Entries, entryToPB(e))
	}
	return out, nil
}

// entryToStored converts one request entry to the stored logEntry shape.
// Entry-level LogName, Resource and Severity win; LogName and Resource fall
// back to the request-level defaults. The real v2 API has no request-level
// severity, so a missing entry severity stays DEFAULT.
func entryToStored(entry *pb.LogEntry, req *pb.WriteLogEntriesRequest) logEntry {
	e := logEntry{
		LogName:   entry.GetLogName(),
		Resource:  resourceMapFromPB(entry.GetResource()),
		Timestamp: time.Now().UTC(),
		Severity:  "DEFAULT",
		InsertID:  entry.GetInsertId(),
	}
	if entry.GetTimestamp() != nil {
		e.Timestamp = entry.GetTimestamp().AsTime()
	}
	if name, ok := severityByRank[int(entry.GetSeverity())]; ok {
		e.Severity = name
	}
	if name := entry.GetTextPayload(); name != "" {
		e.TextPayload = name
	}
	if st := entry.GetJsonPayload(); st != nil {
		e.JSONPayload = st.AsMap()
	}
	e.Labels = labelsToMap(entry.GetLabels())

	if e.LogName == "" {
		e.LogName = req.GetLogName()
	}
	if e.Resource == nil {
		e.Resource = resourceMapFromPB(req.GetResource())
	}
	return e
}

// resourceMapFromPB flattens a pb MonitoredResource to the stored map shape.
func resourceMapFromPB(r *monitoredres.MonitoredResource) map[string]any {
	if r == nil {
		return nil
	}
	m := map[string]any{"type": r.GetType()}
	if labels := r.GetLabels(); len(labels) > 0 {
		lm := make(map[string]any, len(labels))
		for k, v := range labels {
			lm[k] = v
		}
		m["labels"] = lm
	}
	return m
}

// resourceMapToPB flattens the stored resource map to a pb MonitoredResource.
func resourceMapToPB(m map[string]any) *monitoredres.MonitoredResource {
	if m == nil {
		return nil
	}
	r := &monitoredres.MonitoredResource{}
	if t, ok := m["type"].(string); ok {
		r.Type = t
	}
	if labels, ok := m["labels"].(map[string]any); ok {
		r.Labels = make(map[string]string, len(labels))
		for k, v := range labels {
			if s, ok := v.(string); ok {
				r.Labels[k] = s
			}
		}
		if len(r.Labels) == 0 {
			r.Labels = nil
		}
	}
	return r
}

func labelsToMap(m map[string]string) map[string]any {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func labelsToStringMap(m map[string]any) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// entryToPB converts a stored entry to the pb LogEntry the client reads back.
func entryToPB(e logEntry) *pb.LogEntry {
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now().UTC()
	}
	le := &pb.LogEntry{
		LogName:   e.LogName,
		Severity:  severityToEnum(e.Severity),
		Timestamp: timestamppb.New(e.Timestamp),
		InsertId:  e.InsertID,
		Labels:    labelsToStringMap(e.Labels),
		Resource:  resourceMapToPB(e.Resource),
	}
	if e.TextPayload != "" {
		le.Payload = &pb.LogEntry_TextPayload{TextPayload: e.TextPayload}
	} else if e.JSONPayload != nil {
		if st, err := structpb.NewStruct(e.JSONPayload); err == nil {
			le.Payload = &pb.LogEntry_JsonPayload{JsonPayload: st}
		}
	}
	return le
}

func severityToEnum(s string) loggingtype.LogSeverity {
	if v, ok := loggingtype.LogSeverity_value[strings.ToUpper(s)]; ok {
		return loggingtype.LogSeverity(v)
	}
	return loggingtype.LogSeverity_DEFAULT
}
