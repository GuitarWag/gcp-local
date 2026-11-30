package pubsub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	pb "cloud.google.com/go/pubsub/apiv1/pubsubpb"
	"github.com/GuitarWag/gcp-local/internal/state"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// RegisterGRPC attaches the Publisher and Subscriber services to the grpc Server.
func (s *Service) RegisterGRPC(g *grpc.Server) {
	pb.RegisterPublisherServer(g, &publisherServer{svc: s})
	pb.RegisterSubscriberServer(g, &subscriberServer{svc: s})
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
	data, err := p.svc.store.Get(nsTopics, req.GetTopic())
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return nil, status.Error(codes.NotFound, "topic not found")
		}
		return nil, status.Error(codes.Internal, err.Error())
	}
	var t topicResource
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	return topicPB(t), nil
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
	topics, err := p.svc.listTopics(req.GetProject() + "/topics/")
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	out := &pb.ListTopicsResponse{}
	for _, t := range topics {
		out.Topics = append(out.Topics, topicPB(t))
	}
	return out, nil
}

func (p *publisherServer) UpdateTopic(_ context.Context, req *pb.UpdateTopicRequest) (*pb.Topic, error) {
	t, err := p.svc.updateTopic(
		req.GetTopic().GetName(),
		req.GetUpdateMask().GetPaths(),
		req.GetTopic().GetLabels(),
		durationString(req.GetTopic().GetMessageRetentionDuration()),
	)
	if err != nil {
		return nil, snapStatus(err)
	}
	return topicPB(t), nil
}

func (p *publisherServer) ListTopicSubscriptions(_ context.Context, req *pb.ListTopicSubscriptionsRequest) (*pb.ListTopicSubscriptionsResponse, error) {
	names, err := p.svc.ListTopicSubscriptions(req.GetTopic())
	if err != nil {
		return nil, snapStatus(err)
	}
	page, next, err := grpcPage(names, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := &pb.ListTopicSubscriptionsResponse{Subscriptions: page}
	if next != "" {
		out.NextPageToken = next
	}
	return out, nil
}

func (p *publisherServer) ListTopicSnapshots(_ context.Context, req *pb.ListTopicSnapshotsRequest) (*pb.ListTopicSnapshotsResponse, error) {
	names, err := p.svc.ListTopicSnapshots(req.GetTopic())
	if err != nil {
		return nil, snapStatus(err)
	}
	page, next, err := grpcPage(names, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := &pb.ListTopicSnapshotsResponse{Snapshots: page}
	if next != "" {
		out.NextPageToken = next
	}
	return out, nil
}

func (p *publisherServer) DetachSubscription(_ context.Context, req *pb.DetachSubscriptionRequest) (*pb.DetachSubscriptionResponse, error) {
	if err := p.svc.detachSubscription(req.GetSubscription()); err != nil {
		return nil, snapStatus(err)
	}
	return &pb.DetachSubscriptionResponse{}, nil
}

type subscriberServer struct {
	pb.UnimplementedSubscriberServer
	svc *Service

	// snapSeq numbers generated snapshot names; a plain counter matches
	// the snap-<n> form the tests can predict.
	snapSeq atomic.Uint64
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
	// The pure-Go layer stores only name, topic, deadline and push config.
	// Persist masked-passed fields such as labels by updating right after
	// create so getSubscription returns the full resource.
	stored, err := s.svc.getSubscription(sub.GetName())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	stored.Labels = sub.GetLabels()
	if ret := sub.GetMessageRetentionDuration(); ret != nil {
		stored.MessageRetentionDuration = durationString(ret)
	}
	if err := s.svc.putSubscription(stored); err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	return subscriptionPB(stored), nil
}

func (s *subscriberServer) GetSubscription(_ context.Context, req *pb.GetSubscriptionRequest) (*pb.Subscription, error) {
	sub, err := s.svc.getSubscription(req.GetSubscription())
	if err != nil {
		return nil, status.Error(codes.NotFound, "subscription not found")
	}
	return subscriptionPB(sub), nil
}

func (s *subscriberServer) DeleteSubscription(_ context.Context, req *pb.DeleteSubscriptionRequest) (*emptypb.Empty, error) {
	if err := s.svc.DeleteSubscription(req.GetSubscription()); err != nil {
		return nil, status.Error(codes.NotFound, "subscription not found")
	}
	return &emptypb.Empty{}, nil
}

func (s *subscriberServer) UpdateSubscription(_ context.Context, req *pb.UpdateSubscriptionRequest) (*pb.Subscription, error) {
	sub := req.GetSubscription()
	var push *pushConfig
	if pc := sub.GetPushConfig(); pc != nil {
		push = &pushConfig{PushEndpoint: pc.GetPushEndpoint()}
	}
	updated, err := s.svc.updateSubscription(
		sub.GetName(),
		req.GetUpdateMask().GetPaths(),
		sub.GetLabels(),
		int(sub.GetAckDeadlineSeconds()),
		push,
		durationString(sub.GetMessageRetentionDuration()),
	)
	if err != nil {
		return nil, snapStatus(err)
	}
	return subscriptionPB(updated), nil
}

func (s *subscriberServer) ListSubscriptions(_ context.Context, req *pb.ListSubscriptionsRequest) (*pb.ListSubscriptionsResponse, error) {
	subs, err := s.svc.listSubscriptionResources(req.GetProject() + "/subscriptions/")
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	page, next, err := grpcPage(subs, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := &pb.ListSubscriptionsResponse{}
	for _, sub := range page {
		out.Subscriptions = append(out.Subscriptions, subscriptionPB(sub))
	}
	if next != "" {
		out.NextPageToken = next
	}
	return out, nil
}

func (s *subscriberServer) ModifyPushConfig(_ context.Context, req *pb.ModifyPushConfigRequest) (*emptypb.Empty, error) {
	var push *pushConfig
	if pc := req.GetPushConfig(); pc != nil {
		if pc.GetPushEndpoint() == "" && !proto.Equal(pc, new(pb.PushConfig)) {
			return nil, status.Error(codes.InvalidArgument, "push_config requires a push_endpoint")
		}
		push = &pushConfig{PushEndpoint: pc.GetPushEndpoint()}
	}
	if err := s.svc.modifyPushConfig(req.GetSubscription(), push); err != nil {
		return nil, snapStatus(err)
	}
	return &emptypb.Empty{}, nil
}

func (s *subscriberServer) Seek(_ context.Context, req *pb.SeekRequest) (*pb.SeekResponse, error) {
	if (req.GetTime() != nil) == (req.GetSnapshot() != "") {
		return nil, status.Error(codes.InvalidArgument, "SeekRequest must set exactly one of time or snapshot")
	}
	at := time.Time{}
	if t := req.GetTime(); t != nil {
		at = t.AsTime()
	}
	if err := s.svc.seek(req.GetSubscription(), at, req.GetSnapshot()); err != nil {
		switch {
		case errors.Is(err, ErrSubMissing):
			return nil, status.Error(codes.NotFound, "subscription not found")
		case errors.Is(err, ErrSnapshotMissing):
			return nil, status.Error(codes.NotFound, "snapshot not found")
		case errors.Is(err, ErrInvalidMask):
			return nil, status.Error(codes.InvalidArgument, "snapshot topic does not match the subscription topic")
		default:
			return nil, status.Error(codes.Internal, err.Error())
		}
	}
	return &pb.SeekResponse{}, nil
}

func (s *subscriberServer) CreateSnapshot(_ context.Context, req *pb.CreateSnapshotRequest) (*pb.Snapshot, error) {
	sub := req.GetSubscription()
	name := req.GetName()
	if name == "" {
		name = fmt.Sprintf("projects/%s/snapshots/snap-%d", subProject(sub), s.snapSeq.Add(1))
	}
	for {
		snap, err := s.svc.createSnapshot(name, sub, req.GetLabels())
		if err == nil {
			return snapshotPB(snap), nil
		}
		// A generated name can collide with an explicit snap-<n>; the
		// next number is free, so retry. An explicit name is a real
		// duplicate and fails.
		if errors.Is(err, ErrAlreadyExists) && req.GetName() == "" {
			name = fmt.Sprintf("projects/%s/snapshots/snap-%d", subProject(sub), s.snapSeq.Add(1))
			continue
		}
		return nil, snapStatus(err)
	}
}

func (s *subscriberServer) GetSnapshot(_ context.Context, req *pb.GetSnapshotRequest) (*pb.Snapshot, error) {
	snap, err := s.svc.getSnapshot(req.GetSnapshot())
	if err != nil {
		return nil, snapStatus(err)
	}
	return snapshotPB(snap), nil
}

func (s *subscriberServer) ListSnapshots(_ context.Context, req *pb.ListSnapshotsRequest) (*pb.ListSnapshotsResponse, error) {
	snaps, err := s.svc.listSnapshots(req.GetProject() + "/snapshots/")
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	page, next, err := grpcPage(snaps, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := &pb.ListSnapshotsResponse{}
	for _, snap := range page {
		out.Snapshots = append(out.Snapshots, snapshotPB(snap))
	}
	if next != "" {
		out.NextPageToken = next
	}
	return out, nil
}

func (s *subscriberServer) UpdateSnapshot(_ context.Context, req *pb.UpdateSnapshotRequest) (*pb.Snapshot, error) {
	snap, err := s.svc.updateSnapshot(
		req.GetSnapshot().GetName(),
		req.GetUpdateMask().GetPaths(),
		req.GetSnapshot().GetLabels(),
	)
	if err != nil {
		return nil, snapStatus(err)
	}
	return snapshotPB(snap), nil
}

func (s *subscriberServer) DeleteSnapshot(_ context.Context, req *pb.DeleteSnapshotRequest) (*emptypb.Empty, error) {
	if err := s.svc.DeleteSnapshot(req.GetSnapshot()); err != nil {
		return nil, snapStatus(err)
	}
	return &emptypb.Empty{}, nil
}

// topicPB maps the stored topic onto the google.pubsub.v1 Topic wire shape.
func topicPB(t topicResource) *pb.Topic {
	out := &pb.Topic{Name: t.Name, Labels: t.Labels}
	if t.MessageRetentionDuration != "" {
		out.MessageRetentionDuration = durationPB(t.MessageRetentionDuration)
	}
	return out
}

// subscriptionPB maps the stored subscription onto the
// google.pubsub.v1 Subscription wire shape.
func subscriptionPB(sub subscriptionResource) *pb.Subscription {
	out := &pb.Subscription{
		Name:               sub.Name,
		Topic:              sub.Topic,
		AckDeadlineSeconds: int32(sub.AckDeadlineSeconds),
		Labels:             sub.Labels,
		Detached:           sub.Detached,
	}
	if sub.PushConfig != nil {
		out.PushConfig = &pb.PushConfig{PushEndpoint: sub.PushConfig.PushEndpoint}
	}
	if sub.MessageRetentionDuration != "" {
		out.MessageRetentionDuration = durationPB(sub.MessageRetentionDuration)
	}
	return out
}

// snapshotPB maps the stored snapshot onto the google.pubsub.v1 Snapshot
// wire shape.
func snapshotPB(snap snapshotResource) *pb.Snapshot {
	out := &pb.Snapshot{Name: snap.Name, Topic: snap.Topic, Labels: snap.Labels}
	if !snap.ExpireTime.IsZero() {
		out.ExpireTime = timestamppb.New(snap.ExpireTime)
	}
	return out
}

func (s *subscriberServer) Pull(_ context.Context, req *pb.PullRequest) (*pb.PullResponse, error) {
	sub, err := s.svc.getSubscription(req.GetSubscription())
	if err != nil {
		return nil, status.Error(codes.NotFound, "subscription not found")
	}
	if sub.Detached {
		return nil, status.Error(codes.FailedPrecondition, "Subscription has been detached. To recover, delete and recreate the subscription.")
	}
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
	sub, err := s.svc.getSubscription(subName)
	if err != nil {
		return status.Error(codes.NotFound, "subscription not found")
	}
	if sub.Detached {
		return status.Error(codes.FailedPrecondition, "Subscription has been detached. To recover, delete and recreate the subscription.")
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
