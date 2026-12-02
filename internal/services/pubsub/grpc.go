package pubsub

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	pb "cloud.google.com/go/pubsub/apiv1/pubsubpb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// RegisterGRPC attaches the Publisher, Subscriber and Schema services to the grpc Server.
func (s *Service) RegisterGRPC(g *grpc.Server) {
	pb.RegisterPublisherServer(g, &publisherServer{svc: s})
	pb.RegisterSubscriberServer(g, &subscriberServer{svc: s})
	pb.RegisterSchemaServiceServer(g, &schemaServer{svc: s})
}

type publisherServer struct {
	pb.UnimplementedPublisherServer
	svc *Service
}

func (p *publisherServer) CreateTopic(_ context.Context, t *pb.Topic) (*pb.Topic, error) {
	if err := p.svc.CreateTopic(t.GetName()); err != nil {
		if errors.Is(err, ErrAlreadyExists) {
			return nil, status.Error(codes.AlreadyExists, err.Error())
		}
		return nil, status.Error(codes.Internal, err.Error())
	}
	return &pb.Topic{Name: t.GetName()}, nil
}

func (p *publisherServer) GetTopic(_ context.Context, req *pb.GetTopicRequest) (*pb.Topic, error) {
	ok, err := p.svc.GetTopic(req.GetTopic())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	if !ok {
		return nil, status.Error(codes.NotFound, "topic not found")
	}
	return &pb.Topic{Name: req.GetTopic()}, nil
}

func (p *publisherServer) DeleteTopic(_ context.Context, req *pb.DeleteTopicRequest) (*emptypb.Empty, error) {
	if err := p.svc.DeleteTopic(req.GetTopic()); err != nil {
		return nil, status.Error(codes.NotFound, "topic not found")
	}
	return &emptypb.Empty{}, nil
}

func (p *publisherServer) Publish(_ context.Context, req *pb.PublishRequest) (*pb.PublishResponse, error) {
	msgs := make([]Message, 0, len(req.GetMessages()))
	for _, m := range req.GetMessages() {
		msgs = append(msgs, Message{
			Data:        m.GetData(),
			Attributes:  m.GetAttributes(),
			OrderingKey: m.GetOrderingKey(),
		})
	}
	ids, err := p.svc.PublishMessages(req.GetTopic(), msgs)
	if err != nil {
		if errors.Is(err, ErrTopicMissing) {
			return nil, status.Error(codes.NotFound, "topic not found: "+req.GetTopic())
		}
		return nil, status.Error(codes.Internal, err.Error())
	}
	return &pb.PublishResponse{MessageIds: ids}, nil
}

func (p *publisherServer) ListTopics(_ context.Context, req *pb.ListTopicsRequest) (*pb.ListTopicsResponse, error) {
	names, err := p.svc.ListTopics(req.GetProject() + "/topics/")
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	out := &pb.ListTopicsResponse{}
	for _, n := range names {
		out.Topics = append(out.Topics, &pb.Topic{Name: n})
	}
	return out, nil
}

type subscriberServer struct {
	pb.UnimplementedSubscriberServer
	svc *Service
}

func (s *subscriberServer) CreateSubscription(_ context.Context, sub *pb.Subscription) (*pb.Subscription, error) {
	push := ""
	if pc := sub.GetPushConfig(); pc != nil {
		push = pc.GetPushEndpoint()
	}
	if err := s.svc.CreateSubscription(sub.GetName(), sub.GetTopic(), int(sub.GetAckDeadlineSeconds()), push); err != nil {
		if errors.Is(err, ErrTopicMissing) {
			return nil, status.Error(codes.NotFound, "topic not found")
		}
		if errors.Is(err, ErrAlreadyExists) {
			return nil, status.Error(codes.AlreadyExists, err.Error())
		}
		return nil, status.Error(codes.Internal, err.Error())
	}
	ack := sub.GetAckDeadlineSeconds()
	if ack == 0 {
		ack = 10
	}
	return &pb.Subscription{
		Name:               sub.GetName(),
		Topic:              sub.GetTopic(),
		AckDeadlineSeconds: ack,
		PushConfig:         sub.GetPushConfig(),
	}, nil
}

func (s *subscriberServer) GetSubscription(_ context.Context, req *pb.GetSubscriptionRequest) (*pb.Subscription, error) {
	sub, err := s.svc.getSubscription(req.GetSubscription())
	if err != nil {
		return nil, status.Error(codes.NotFound, "subscription not found")
	}
	var push *pb.PushConfig
	if sub.PushConfig != nil {
		push = &pb.PushConfig{PushEndpoint: sub.PushConfig.PushEndpoint}
	}
	return &pb.Subscription{
		Name:               req.GetSubscription(),
		Topic:              sub.Topic,
		AckDeadlineSeconds: int32(sub.AckDeadlineSeconds),
		PushConfig:         push,
	}, nil
}

func (s *subscriberServer) DeleteSubscription(_ context.Context, req *pb.DeleteSubscriptionRequest) (*emptypb.Empty, error) {
	if err := s.svc.DeleteSubscription(req.GetSubscription()); err != nil {
		return nil, status.Error(codes.NotFound, "subscription not found")
	}
	return &emptypb.Empty{}, nil
}

func (s *subscriberServer) Pull(_ context.Context, req *pb.PullRequest) (*pb.PullResponse, error) {
	msgs, err := s.svc.PullMessages(req.GetSubscription(), int(req.GetMaxMessages()))
	if err != nil {
		return nil, status.Error(codes.NotFound, "subscription not found")
	}
	out := &pb.PullResponse{}
	for _, m := range msgs {
		out.ReceivedMessages = append(out.ReceivedMessages, &pb.ReceivedMessage{
			AckId: m.AckID,
			Message: &pb.PubsubMessage{
				MessageId:   m.Message.ID,
				Data:        m.Message.Data,
				Attributes:  m.Message.Attributes,
				OrderingKey: m.Message.OrderingKey,
			},
		})
	}
	return out, nil
}

func (s *subscriberServer) Acknowledge(_ context.Context, req *pb.AcknowledgeRequest) (*emptypb.Empty, error) {
	if err := s.svc.Acknowledge(req.GetSubscription(), req.GetAckIds()); err != nil {
		return nil, status.Error(codes.NotFound, "subscription not found")
	}
	return &emptypb.Empty{}, nil
}

func (s *subscriberServer) ModifyAckDeadline(_ context.Context, req *pb.ModifyAckDeadlineRequest) (*emptypb.Empty, error) {
	if err := s.svc.ModifyAckDeadline(req.GetSubscription(), req.GetAckIds(), int(req.GetAckDeadlineSeconds())); err != nil {
		return nil, status.Error(codes.NotFound, "subscription not found")
	}
	return &emptypb.Empty{}, nil
}

func (s *subscriberServer) StreamingPull(stream pb.Subscriber_StreamingPullServer) error {
	// First request carries the subscription name and initial config.
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	subName := first.GetSubscription()
	if subName == "" {
		return status.Error(codes.InvalidArgument, "subscription required")
	}
	if _, err := s.svc.getSubscription(subName); err != nil {
		return status.Error(codes.NotFound, "subscription not found")
	}

	// Process any acks/modAcks in the first request and then run reader+pusher loops.
	if len(first.GetAckIds()) > 0 {
		_ = s.svc.Acknowledge(subName, first.GetAckIds())
	}

	ctx := stream.Context()
	recvErr := make(chan error, 1)
	go func() {
		for {
			req, err := stream.Recv()
			if errors.Is(err, io.EOF) {
				recvErr <- nil
				return
			}
			if err != nil {
				recvErr <- err
				return
			}
			if ids := req.GetAckIds(); len(ids) > 0 {
				_ = s.svc.Acknowledge(subName, ids)
			}
			if mIDs := req.GetModifyDeadlineAckIds(); len(mIDs) > 0 {
				secs := req.GetModifyDeadlineSeconds()
				sec := 0
				if len(secs) > 0 {
					sec = int(secs[0])
				}
				_ = s.svc.ModifyAckDeadline(subName, mIDs, sec)
			}
		}
	}()

	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-recvErr:
			return err
		case <-ticker.C:
			msgs, err := s.svc.PullMessages(subName, 100)
			if err != nil {
				return status.Error(codes.Internal, err.Error())
			}
			if len(msgs) == 0 {
				continue
			}
			resp := &pb.StreamingPullResponse{}
			for _, m := range msgs {
				resp.ReceivedMessages = append(resp.ReceivedMessages, &pb.ReceivedMessage{
					AckId: m.AckID,
					Message: &pb.PubsubMessage{
						MessageId:   m.Message.ID,
						Data:        m.Message.Data,
						Attributes:  m.Message.Attributes,
						OrderingKey: m.Message.OrderingKey,
					},
				})
			}
			if err := stream.Send(resp); err != nil {
				return err
			}
		}
	}
}

// schemaServer implements the SchemaService gRPC API over the core schema API.
type schemaServer struct {
	pb.UnimplementedSchemaServiceServer
	svc *Service
}

func schemaTypeFromPB(t pb.Schema_Type) (string, error) {
	switch t {
	case pb.Schema_PROTOCOL_BUFFER:
		return SchemaTypeProtocolBuffer, nil
	case pb.Schema_AVRO:
		return SchemaTypeAvro, nil
	}
	return "", status.Error(codes.InvalidArgument, "unsupported schema type: "+t.String())
}

func schemaTypeToPB(s string) (pb.Schema_Type, error) {
	switch s {
	case "":
		return pb.Schema_TYPE_UNSPECIFIED, nil
	case SchemaTypeProtocolBuffer:
		return pb.Schema_PROTOCOL_BUFFER, nil
	case SchemaTypeAvro:
		return pb.Schema_AVRO, nil
	}
	return pb.Schema_TYPE_UNSPECIFIED, status.Error(codes.Internal, "unknown schema type: "+s)
}

func schemaViewFromPB(v pb.SchemaView) SchemaView {
	switch v {
	case pb.SchemaView_BASIC:
		return SchemaViewBasic
	case pb.SchemaView_FULL:
		return SchemaViewFull
	}
	return ""
}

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

func resourceToPB(r *schemaResource) (*pb.Schema, error) {
	if r == nil {
		return nil, nil
	}
	t, err := schemaTypeToPB(r.Type)
	if err != nil {
		return nil, err
	}
	out := &pb.Schema{Name: r.Name, Type: t, Definition: r.Definition, RevisionId: r.RevisionID}
	if r.RevisionCreateTime != "" {
		ts, err := time.Parse(time.RFC3339, r.RevisionCreateTime)
		if err != nil {
			return nil, status.Error(codes.Internal, "bad revision create time: "+err.Error())
		}
		out.RevisionCreateTime = timestamppb.New(ts)
	}
	return out, nil
}

func schemaResp(res *schemaResource, err error) (*pb.Schema, error) {
	if err != nil {
		return nil, schemaError(err)
	}
	return resourceToPB(res)
}

// paginateSchemas converts and pages resources; pageSize <= 0 returns everything, no token.
func paginateSchemas(rs []*schemaResource, pageSize int32, pageToken string) ([]*pb.Schema, string, error) {
	items := make([]*pb.Schema, 0, len(rs))
	for _, r := range rs {
		p, err := resourceToPB(r)
		if err != nil {
			return nil, "", err
		}
		items = append(items, p)
	}
	if pageSize <= 0 {
		return items, "", nil
	}
	var offset int
	if pageToken != "" {
		b, err := base64.StdEncoding.DecodeString(pageToken)
		if err == nil {
			offset, err = strconv.Atoi(string(b))
		}
		if err != nil || offset < 0 {
			return nil, "", status.Error(codes.InvalidArgument, "invalid page token")
		}
	}
	offset = min(offset, len(items))
	end := min(offset+int(pageSize), len(items))
	var next string
	if end < len(items) {
		next = base64.StdEncoding.EncodeToString([]byte(strconv.Itoa(end)))
	}
	return items[offset:end], next, nil
}

func revNameWithID(name, revID string) (string, error) {
	if strings.Contains(name, "@") {
		return name, nil
	}
	if revID == "" {
		return "", status.Error(codes.InvalidArgument, "revision_id required")
	}
	return name + "@" + revID, nil
}

func (s *schemaServer) CreateSchema(_ context.Context, req *pb.CreateSchemaRequest) (*pb.Schema, error) {
	parent := req.GetParent()
	if parent == "" {
		parent = "projects/" + s.svc.project
	}
	sch := req.GetSchema()
	if sch == nil {
		return nil, status.Error(codes.InvalidArgument, "schema required")
	}
	schemaID := req.GetSchemaId()
	if schemaID == "" {
		return nil, status.Error(codes.InvalidArgument, "schema_id required")
	}
	schemaType, err := schemaTypeFromPB(sch.GetType())
	if err != nil {
		return nil, err
	}
	res, err := s.svc.createSchema(parent+"/schemas/"+schemaID, schemaType, sch.GetDefinition())
	return schemaResp(res, err)
}

func (s *schemaServer) GetSchema(_ context.Context, req *pb.GetSchemaRequest) (*pb.Schema, error) {
	res, err := s.svc.getSchema(req.GetName(), schemaViewFromPB(req.GetView()))
	return schemaResp(res, err)
}

func (s *schemaServer) ListSchemas(_ context.Context, req *pb.ListSchemasRequest) (*pb.ListSchemasResponse, error) {
	res, err := s.svc.listSchemas(schemaViewFromPB(req.GetView()))
	if err != nil {
		return nil, schemaError(err)
	}
	page, next, err := paginateSchemas(res, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	return &pb.ListSchemasResponse{Schemas: page, NextPageToken: next}, nil
}

func (s *schemaServer) DeleteSchema(_ context.Context, req *pb.DeleteSchemaRequest) (*emptypb.Empty, error) {
	if err := s.svc.deleteSchema(req.GetName()); err != nil {
		return nil, schemaError(err)
	}
	return &emptypb.Empty{}, nil
}

func (s *schemaServer) CommitSchema(_ context.Context, req *pb.CommitSchemaRequest) (*pb.Schema, error) {
	sch := req.GetSchema()
	if sch == nil {
		return nil, status.Error(codes.InvalidArgument, "schema required")
	}
	schemaType, err := schemaTypeFromPB(sch.GetType())
	if err != nil {
		return nil, err
	}
	res, err := s.svc.commitSchema(req.GetName(), schemaType, sch.GetDefinition())
	return schemaResp(res, err)
}

func (s *schemaServer) RollbackSchema(_ context.Context, req *pb.RollbackSchemaRequest) (*pb.Schema, error) {
	name, err := revNameWithID(req.GetName(), req.GetRevisionId())
	if err != nil {
		return nil, err
	}
	res, err := s.svc.rollbackSchema(name)
	return schemaResp(res, err)
}

func (s *schemaServer) DeleteSchemaRevision(_ context.Context, req *pb.DeleteSchemaRevisionRequest) (*pb.Schema, error) {
	name, err := revNameWithID(req.GetName(), req.GetRevisionId())
	if err != nil {
		return nil, err
	}
	baseName, _ := splitSchemaName(name)
	if err := s.svc.deleteSchemaRevision(name); err != nil {
		return nil, schemaError(err)
	}
	res, err := s.svc.getSchema(baseName, SchemaViewFull)
	return schemaResp(res, err)
}

func (s *schemaServer) ListSchemaRevisions(_ context.Context, req *pb.ListSchemaRevisionsRequest) (*pb.ListSchemaRevisionsResponse, error) {
	res, err := s.svc.listSchemaRevisions(req.GetName(), schemaViewFromPB(req.GetView()))
	if err != nil {
		return nil, schemaError(err)
	}
	page, next, err := paginateSchemas(res, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	return &pb.ListSchemaRevisionsResponse{Schemas: page, NextPageToken: next}, nil
}

func (s *schemaServer) ValidateSchema(_ context.Context, req *pb.ValidateSchemaRequest) (*pb.ValidateSchemaResponse, error) {
	sch := req.GetSchema()
	if sch == nil {
		return nil, status.Error(codes.InvalidArgument, "schema required")
	}
	schemaType, err := schemaTypeFromPB(sch.GetType())
	if err != nil {
		return nil, err
	}
	if err := s.svc.validateSchema(schemaType, sch.GetDefinition()); err != nil {
		return nil, schemaError(err)
	}
	return &pb.ValidateSchemaResponse{}, nil
}

func (s *schemaServer) ValidateMessage(_ context.Context, req *pb.ValidateMessageRequest) (*pb.ValidateMessageResponse, error) {
	var adhoc *schemaInput
	if sch := req.GetSchema(); sch != nil {
		schemaType, err := schemaTypeFromPB(sch.GetType())
		if err != nil {
			return nil, err
		}
		adhoc = &schemaInput{Type: schemaType, Definition: sch.GetDefinition()}
	}
	// Encoding is accepted but not checked; validation is shallow.
	if err := s.svc.validateMessage(req.GetName(), adhoc); err != nil {
		return nil, schemaError(err)
	}
	return &pb.ValidateMessageResponse{}, nil
}
