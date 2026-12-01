package gcplocaltest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/pubsub"
	pb "cloud.google.com/go/pubsub/apiv1/pubsubpb"
	"google.golang.org/api/iterator"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

// pullSync pulls up to max messages through the SDK's synchronous Receive
// path. It returns the payload strings; the receive context bounds the wait.
func pullSync(t *testing.T, client *pubsub.Client, ctx context.Context, name string, max int) []string {
	t.Helper()
	msgs := pullSyncMsgs(t, client, ctx, name, max)
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, string(m.Data))
	}
	return out
}

// pullSyncMsgs pulls up to max messages and returns them whole.
func pullSyncMsgs(t *testing.T, client *pubsub.Client, ctx context.Context, name string, max int) []*pubsub.Message {
	t.Helper()
	sub := client.Subscription(name)
	sub.ReceiveSettings.Synchronous = true
	sub.ReceiveSettings.NumGoroutines = 1
	var mu sync.Mutex
	var got []*pubsub.Message
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	err := sub.Receive(cctx, func(_ context.Context, m *pubsub.Message) {
		mu.Lock()
		if len(got) < max {
			got = append(got, m)
		}
		mu.Unlock()
		m.Ack()
	})
	if err != nil && status.Code(err) != codes.DeadlineExceeded && err != context.DeadlineExceeded {
		t.Fatalf("receive %s: %v", name, err)
	}
	return got
}

// publishSync publishes payloads and blocks until the server acks them.
func publishSync(t *testing.T, topic *pubsub.Topic, ctx context.Context, payloads ...string) {
	t.Helper()
	for _, p := range payloads {
		r := topic.Publish(ctx, &pubsub.Message{Data: []byte(p)})
		if _, err := r.Get(ctx); err != nil {
			t.Fatalf("publish %q: %v", p, err)
		}
	}
}

func TestPubSubTopicsIteratorAndUpdateLabels(t *testing.T) {
	em := testutil.Start(t)
	client := newPubSubClient(t, em)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	for _, id := range []string{"goit-b", "goit-a", "goit-c"} {
		if _, err := client.CreateTopic(ctx, id); err != nil {
			t.Fatalf("create topic %s: %v", id, err)
		}
	}
	var names []string
	it := client.Topics(ctx)
	for {
		tp, err := it.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			t.Fatalf("topics iterator: %v", err)
		}
		cfg, err := tp.Config(ctx)
		if err != nil {
			t.Fatalf("topic config %s: %v", tp.ID(), err)
		}
		if cfg.Labels == nil {
			cfg.Labels = map[string]string{}
		}
		names = append(names, tp.ID())
	}
	if len(names) != 3 {
		t.Fatalf("topics = %v, want 3", names)
	}
	if !sort.StringsAreSorted(names) {
		t.Errorf("topics not sorted: %v", names)
	}

	topic := client.Topic("goit-a")
	upd, err := topic.Update(ctx, pubsub.TopicConfigToUpdate{Labels: map[string]string{"env": "go"}})
	if err != nil {
		t.Fatalf("topic update: %v", err)
	}
	if upd.Labels["env"] != "go" {
		t.Errorf("updated labels = %v, want env=go", upd.Labels)
	}
	cfg, err := topic.Config(ctx)
	if err != nil {
		t.Fatalf("topic config: %v", err)
	}
	if cfg.Labels["env"] != "go" {
		t.Errorf("labels after update = %v, want env=go", cfg.Labels)
	}

	// An unknown mask path fails with INVALID_ARGUMENT.
	_, err = topic.Update(ctx, pubsub.TopicConfigToUpdate{})
	if err == nil {
		t.Errorf("empty topic update accepted, want error")
	}
}

func TestPubSubSubscriptionsIteratorUpdateAndCreateLabels(t *testing.T) {
	em := testutil.Start(t)
	client := newPubSubClient(t, em)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	topic, err := client.CreateTopic(ctx, "gosub-t")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	// Labels at create persist (fix 1db9a34).
	sub, err := client.CreateSubscription(ctx, "gosub-labeled", pubsub.SubscriptionConfig{
		Topic:       topic,
		AckDeadline: 20 * time.Second,
		Labels:      map[string]string{"team": "go"},
	})
	if err != nil {
		t.Fatalf("create sub: %v", err)
	}
	cfg, err := sub.Config(ctx)
	if err != nil {
		t.Fatalf("sub config: %v", err)
	}
	if cfg.Labels["team"] != "go" {
		t.Errorf("labels at create = %v, want team=go", cfg.Labels)
	}
	if cfg.Topic.String() != "projects/"+project+"/topics/gosub-t" {
		t.Errorf("topic = %q, want projects/%s/topics/gosub-t", cfg.Topic.String(), project)
	}
	if cfg.AckDeadline != 20*time.Second {
		t.Errorf("ack deadline = %v, want 20s", cfg.AckDeadline)
	}
	if _, err := client.CreateSubscription(ctx, "gosub-plain", pubsub.SubscriptionConfig{
		Topic: topic, AckDeadline: 10 * time.Second,
	}); err != nil {
		t.Fatalf("create plain sub: %v", err)
	}

	var names []string
	it := client.Subscriptions(ctx)
	for {
		s2, err := it.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			t.Fatalf("subscriptions iterator: %v", err)
		}
		names = append(names, s2.ID())
	}
	if len(names) != 2 {
		t.Fatalf("subscriptions = %v, want 2", names)
	}
	if !sort.StringsAreSorted(names) {
		t.Errorf("subscriptions not sorted: %v", names)
	}

	upd, err := sub.Update(ctx, pubsub.SubscriptionConfigToUpdate{
		Labels:      map[string]string{"team": "go2"},
		AckDeadline: 33 * time.Second,
	})
	if err != nil {
		t.Fatalf("sub update: %v", err)
	}
	if upd.Labels["team"] != "go2" || upd.AckDeadline != 33*time.Second {
		t.Errorf("update = labels %v deadline %v, want team=go2 33s", upd.Labels, upd.AckDeadline)
	}
	if _, err := sub.Update(ctx, pubsub.SubscriptionConfigToUpdate{}); err == nil {
		t.Errorf("empty subscription update accepted, want error")
	}
}

func TestPubSubSnapshotLifecycle(t *testing.T) {
	em := testutil.Start(t)
	client := newPubSubClient(t, em)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	topic, err := client.CreateTopic(ctx, "gosnap-t")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	sub, err := client.CreateSubscription(ctx, "gosnap-s", pubsub.SubscriptionConfig{Topic: topic})
	if err != nil {
		t.Fatalf("create sub: %v", err)
	}

	// CreateSnapshot through the SDK sends no labels; add them with raw gRPC
	// to cover labels on create too.
	conn, err := grpc.NewClient(em.Host, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	subc := pb.NewSubscriberClient(conn)

	snap, err := sub.CreateSnapshot(ctx, "gosnap-a")
	if err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	if snap.Topic.String() != "projects/"+project+"/topics/gosnap-t" {
		t.Errorf("snapshot topic = %q, want gosnap-t", snap.Topic.String())
	}
	if _, err := subc.CreateSnapshot(ctx, &pb.CreateSnapshotRequest{
		Name:         "projects/" + project + "/snapshots/gosnap-labeled",
		Subscription: "projects/" + project + "/subscriptions/gosnap-s",
		Labels:       map[string]string{"src": "grpc"},
	}); err != nil {
		t.Fatalf("create labeled snapshot: %v", err)
	}

	// Duplicate name -> ALREADY_EXISTS.
	_, err = sub.CreateSnapshot(ctx, "gosnap-a")
	if status.Code(err) != codes.AlreadyExists {
		t.Errorf("duplicate snapshot code = %v, want AlreadyExists", status.Code(err))
	}

	// List shows both, sorted, with labels.
	var seen []string
	snapIt := client.Snapshots(ctx)
	for {
		sc, err := snapIt.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			t.Fatalf("snapshots iterator: %v", err)
		}
		seen = append(seen, sc.ID())
		if sc.ID() == "gosnap-labeled" && sc.Labels["src"] != "grpc" {
			t.Errorf("labeled snapshot labels = %v, want src=grpc", sc.Labels)
		}
	}
	if len(seen) != 2 || !sort.StringsAreSorted(seen) {
		t.Errorf("snapshots = %v, want [gosnap-a gosnap-labeled] sorted", seen)
	}

	// SetLabels round-trips.
	sc, err := snap.SetLabels(ctx, map[string]string{"stage": "two"})
	if err != nil {
		t.Fatalf("SetLabels: %v", err)
	}
	if sc.Labels["stage"] != "two" {
		t.Errorf("SetLabels result = %v, want stage=two", sc.Labels)
	}
	cfgIt := client.Snapshots(ctx)
	for {
		next, err := cfgIt.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			t.Fatalf("snapshots iterator: %v", err)
		}
		if next.ID() == "gosnap-a" && next.Labels["stage"] != "two" {
			t.Errorf("labels after SetLabels = %v, want stage=two", next.Labels)
		}
	}

	// Missing snapshot -> NOT_FOUND.
	if err := client.Snapshot("gosnap-missing").Delete(ctx); status.Code(err) != codes.NotFound {
		t.Errorf("delete missing snapshot code = %v, want NotFound", status.Code(err))
	}

	if err := snap.Delete(ctx); err != nil {
		t.Fatalf("delete snapshot: %v", err)
	}
	snapIt = client.Snapshots(ctx)
	for {
		sc2, err := snapIt.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			t.Fatalf("snapshots iterator: %v", err)
		}
		if sc2.ID() == "gosnap-a" {
			t.Errorf("deleted snapshot still listed")
		}
	}
}

func TestPubSubSeekByTime(t *testing.T) {
	em := testutil.Start(t)
	client := newPubSubClient(t, em)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	topic, err := client.CreateTopic(ctx, "goseek-t")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	sub, err := client.CreateSubscription(ctx, "goseek-s", pubsub.SubscriptionConfig{
		Topic: topic, AckDeadline: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("create sub: %v", err)
	}

	publishSync(t, topic, ctx, "early-1")
	// Pull the first message and use its exact PublishTime as the cutoff.
	// The seek drops entries with PublishTime <= cutoff, so that message goes
	// deterministically; everything published afterwards is strictly later
	// and stays.
	early := pullSyncMsgs(t, client, ctx, "goseek-s", 1)
	if len(early) != 1 || string(early[0].Data) != "early-1" {
		t.Fatalf("pre-seek pull = %v, want [early-1]", early)
	}
	cutoff := early[0].PublishTime
	publishSync(t, topic, ctx, "early-2", "late-1", "late-2")

	// Keep the backlog unacked; seek drops entries at or before the cutoff.
	if err := sub.SeekToTime(ctx, cutoff); err != nil {
		t.Fatalf("seek: %v", err)
	}
	got := pullSync(t, client, ctx, "goseek-s", 10)
	sort.Strings(got)
	if len(got) != 3 || got[0] != "early-2" || got[1] != "late-1" || got[2] != "late-2" {
		t.Errorf("after seek = %v, want [early-2 late-1 late-2]", got)
	}
}

// TestPubSubSeekToTimeReplaysAcked pins the replay rule: a seek to a time
// before a message's publish time marks that message unacknowledged again,
// even when a pull already acked it (accept scenario S7).
func TestPubSubSeekToTimeReplaysAcked(t *testing.T) {
	em := testutil.Start(t)
	client := newPubSubClient(t, em)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	topic, err := client.CreateTopic(ctx, "goseekr-t")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	sub, err := client.CreateSubscription(ctx, "goseekr-s", pubsub.SubscriptionConfig{
		Topic: topic, AckDeadline: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("create sub: %v", err)
	}

	publishSync(t, topic, ctx, "replay-1")
	acked := pullSyncMsgs(t, client, ctx, "goseekr-s", 1)
	if len(acked) != 1 || string(acked[0].Data) != "replay-1" {
		t.Fatalf("first pull = %v, want [replay-1]", acked)
	}

	// Seek to one minute before the message was published. The acked
	// message must rejoin the backlog.
	before := acked[0].PublishTime.Add(-time.Minute)
	if err := sub.SeekToTime(ctx, before); err != nil {
		t.Fatalf("seek: %v", err)
	}
	got := pullSync(t, client, ctx, "goseekr-s", 10)
	if len(got) != 1 || got[0] != "replay-1" {
		t.Errorf("after seek = %v, want [replay-1]", got)
	}
}

// TestPubSubSeekRestoreKeepsPublishOrder pins the seek ordering rule: a time
// seek that drops as many queue entries as it restores must still deliver the
// rejoined history messages in publish order. Review round-3 finding 1: equal
// drop/rejoin counts used to skip the sort and deliver [m3, m2].
func TestPubSubSeekRestoreKeepsPublishOrder(t *testing.T) {
	em := testutil.Start(t)
	client := newPubSubClient(t, em)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	topic, err := client.CreateTopic(ctx, "goseeko-t")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	sub, err := client.CreateSubscription(ctx, "goseeko-s", pubsub.SubscriptionConfig{
		Topic: topic, AckDeadline: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("create sub: %v", err)
	}

	publishSync(t, topic, ctx, "m1", "m2", "m3")

	base := "http://" + em.Host + "/v1/projects/" + project

	// Raw REST pull: m1 and m2 in delivery order.
	resp, body := doJSON(t, http.MethodPost, base+"/subscriptions/goseeko-s:pull", map[string]any{
		"maxMessages":       2,
		"returnImmediately": true,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pull: %d %s", resp.StatusCode, body)
	}
	type pulledMsg struct {
		AckID   string `json:"ackId"`
		Message struct {
			Data        string `json:"data"`
			PublishTime string `json:"publishTime"`
		} `json:"message"`
	}
	var pullResp struct {
		ReceivedMessages []pulledMsg `json:"receivedMessages"`
	}
	if err := json.Unmarshal(body, &pullResp); err != nil {
		t.Fatalf("decode pull: %v", err)
	}
	if len(pullResp.ReceivedMessages) != 2 {
		t.Fatalf("pull = %d messages, want 2", len(pullResp.ReceivedMessages))
	}
	gotData := make([]string, 0, 2)
	for _, m := range pullResp.ReceivedMessages {
		raw, err := base64.StdEncoding.DecodeString(m.Message.Data)
		if err != nil {
			t.Fatalf("decode message data: %v", err)
		}
		gotData = append(gotData, string(raw))
	}
	if gotData[0] != "m1" || gotData[1] != "m2" {
		t.Fatalf("pull = %v, want [m1 m2]", gotData)
	}
	m1Time, err := time.Parse(time.RFC3339Nano, pullResp.ReceivedMessages[0].Message.PublishTime)
	if err != nil {
		t.Fatalf("parse m1 publishTime: %v", err)
	}

	// m1 goes back to the queue unacked.
	resp, body = doJSON(t, http.MethodPost, base+"/subscriptions/goseeko-s:modifyAckDeadline", map[string]any{
		"ackIds":             []string{pullResp.ReceivedMessages[0].AckID},
		"ackDeadlineSeconds": 0,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("modifyAckDeadline: %d %s", resp.StatusCode, body)
	}

	// m2 is acked: it moves to the seek history.
	resp, body = doJSON(t, http.MethodPost, base+"/subscriptions/goseeko-s:acknowledge", map[string]any{
		"ackIds": []string{pullResp.ReceivedMessages[1].AckID},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("acknowledge: %d %s", resp.StatusCode, body)
	}

	// Dropped == restored == 1: the queue rejoins out of publish order on
	// the unfixed code and the queue stays [m3, m2].
	if err := sub.SeekToTime(ctx, m1Time); err != nil {
		t.Fatalf("seek: %v", err)
	}

	// The SDK Receive delivers callbacks in arbitrary order for messages
	// without ordering keys, so assert the queue's own order via the raw
	// REST pull instead — that is what the seek fix guarantees.
	resp, body = doJSON(t, http.MethodPost, base+"/subscriptions/goseeko-s:pull", map[string]any{
		"maxMessages":       10,
		"returnImmediately": true,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("final pull: %d %s", resp.StatusCode, body)
	}
	var finalResp struct {
		ReceivedMessages []pulledMsg `json:"receivedMessages"`
	}
	if err := json.Unmarshal(body, &finalResp); err != nil {
		t.Fatalf("decode final pull: %v", err)
	}
	got := make([]string, 0, len(finalResp.ReceivedMessages))
	for _, m := range finalResp.ReceivedMessages {
		raw, err := base64.StdEncoding.DecodeString(m.Message.Data)
		if err != nil {
			t.Fatalf("decode final message data: %v", err)
		}
		got = append(got, string(raw))
	}
	if len(got) != 2 || got[0] != "m2" || got[1] != "m3" {
		t.Errorf("after seek = %v, want [m2 m3]", got)
	}
}

// TestPubSubSeekDoesNotRestoreSeekDropped pins the other side of the rule:
// messages a seek dropped stay dropped even when a later seek rewinds
// before their publish time.
func TestPubSubSeekDoesNotRestoreSeekDropped(t *testing.T) {
	em := testutil.Start(t)
	client := newPubSubClient(t, em)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	topic, err := client.CreateTopic(ctx, "goseekd-t")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	sub, err := client.CreateSubscription(ctx, "goseekd-s", pubsub.SubscriptionConfig{
		Topic: topic, AckDeadline: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("create sub: %v", err)
	}

	publishSync(t, topic, ctx, "drop-1")
	first := pullSyncMsgs(t, client, ctx, "goseekd-s", 1)
	if len(first) != 1 || string(first[0].Data) != "drop-1" {
		t.Fatalf("first pull = %v, want [drop-1]", first)
	}
	// Publish after the pull returns: the receive helper acks everything
	// delivered inside its window, so keep-1 must not be in flight yet.
	publishSync(t, topic, ctx, "keep-1")

	// Forward seek past both publish times: keep-1 (unacked) is dropped
	// by the seek, drop-1 (acked) stays acked.
	if err := sub.SeekToTime(ctx, first[0].PublishTime.Add(time.Minute)); err != nil {
		t.Fatalf("forward seek: %v", err)
	}
	if got := pullSync(t, client, ctx, "goseekd-s", 10); len(got) != 0 {
		t.Fatalf("after forward seek = %v, want no messages", got)
	}

	// Rewind before both publish times: only the acked message returns.
	// keep-1 was dropped by a seek, so it never comes back.
	if err := sub.SeekToTime(ctx, first[0].PublishTime.Add(-time.Minute)); err != nil {
		t.Fatalf("rewind seek: %v", err)
	}
	got := pullSync(t, client, ctx, "goseekd-s", 10)
	if len(got) != 1 || got[0] != "drop-1" {
		t.Errorf("after rewind = %v, want [drop-1]", got)
	}
}

func TestPubSubSeekBySnapshot(t *testing.T) {
	em := testutil.Start(t)
	client := newPubSubClient(t, em)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	topic, err := client.CreateTopic(ctx, "goseeksn-t")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	sub, err := client.CreateSubscription(ctx, "goseeksn-s", pubsub.SubscriptionConfig{
		Topic: topic, AckDeadline: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("create sub: %v", err)
	}

	publishSync(t, topic, ctx, "pre-1")
	snap, err := sub.CreateSnapshot(ctx, "goseeksn-snap")
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	publishSync(t, topic, ctx, "post-1", "post-2")

	if err := sub.SeekToSnapshot(ctx, snap.Snapshot); err != nil {
		t.Fatalf("seek to snapshot: %v", err)
	}
	got := pullSync(t, client, ctx, "goseeksn-s", 10)
	sort.Strings(got)
	if len(got) != 2 || got[0] != "post-1" || got[1] != "post-2" {
		t.Errorf("after seek = %v, want [post-1 post-2]", got)
	}
}

func TestPubSubSeekDoesNotResurfaceAcked(t *testing.T) {
	em := testutil.Start(t)
	client := newPubSubClient(t, em)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	topic, err := client.CreateTopic(ctx, "goexp-t")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	sub, err := client.CreateSubscription(ctx, "goexp-s", pubsub.SubscriptionConfig{
		Topic: topic, AckDeadline: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("create sub: %v", err)
	}

	publishSync(t, topic, ctx, "kept-1")
	snap, err := sub.CreateSnapshot(ctx, "goexp-snap")
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	publishSync(t, topic, ctx, "post-1")

	got := pullSync(t, client, ctx, "goexp-s", 10)
	sort.Strings(got)
	if len(got) != 2 {
		t.Fatalf("first pull = %v, want 2 messages", got)
	}

	// The backlog is now acked and expunged; seek must not restore it.
	if err := sub.SeekToSnapshot(ctx, snap.Snapshot); err != nil {
		t.Fatalf("seek: %v", err)
	}
	got = pullSync(t, client, ctx, "goexp-s", 10)
	if len(got) != 0 {
		t.Errorf("after seek = %v, want no messages (expunged never restored)", got)
	}
}

func TestPubSubSeekValidation(t *testing.T) {
	em := testutil.Start(t)
	client := newPubSubClient(t, em)

	conn, err := grpc.NewClient(em.Host, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	subc := pb.NewSubscriberClient(conn)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	topic, err := client.CreateTopic(ctx, "goseekv-t")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	if _, err := client.CreateSubscription(ctx, "goseekv-s", pubsub.SubscriptionConfig{Topic: topic}); err != nil {
		t.Fatalf("create sub: %v", err)
	}
	other, err := client.CreateTopic(ctx, "goseekv-other")
	if err != nil {
		t.Fatalf("create other topic: %v", err)
	}
	otherSub, err := client.CreateSubscription(ctx, "goseekv-other-s", pubsub.SubscriptionConfig{Topic: other})
	if err != nil {
		t.Fatalf("create other sub: %v", err)
	}
	if _, err := subc.CreateSnapshot(ctx, &pb.CreateSnapshotRequest{
		Name:         "projects/" + project + "/snapshots/goseekv-snap",
		Subscription: otherSub.String(),
	}); err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	snapName := "projects/" + project + "/snapshots/goseekv-snap"
	subName := "projects/" + project + "/subscriptions/goseekv-s"

	// Neither target -> INVALID_ARGUMENT.
	_, err = subc.Seek(ctx, &pb.SeekRequest{Subscription: subName})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("seek neither code = %v, want InvalidArgument", status.Code(err))
	}
	// Snapshot bound to another topic -> INVALID_ARGUMENT.
	_, err = subc.Seek(ctx, &pb.SeekRequest{
		Subscription: subName,
		Target:       &pb.SeekRequest_Snapshot{Snapshot: snapName},
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("seek topic mismatch code = %v, want InvalidArgument", status.Code(err))
	}
	// Missing subscription with a valid target -> NOT_FOUND.
	_, err = subc.Seek(ctx, &pb.SeekRequest{
		Subscription: "projects/" + project + "/subscriptions/nope",
		Target:       &pb.SeekRequest_Time{Time: timestamppb.New(time.Now())},
	})
	if status.Code(err) != codes.NotFound {
		t.Errorf("seek missing sub code = %v, want NotFound", status.Code(err))
	}
	_, err = subc.Seek(ctx, &pb.SeekRequest{
		Subscription: subName,
		Target:       &pb.SeekRequest_Snapshot{Snapshot: "projects/" + project + "/snapshots/nope"},
	})
	if status.Code(err) != codes.NotFound {
		t.Errorf("seek missing snapshot code = %v, want NotFound", status.Code(err))
	}
}

func TestPubSubDetachSubscription(t *testing.T) {
	em := testutil.Start(t)
	client := newPubSubClient(t, em)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	topic, err := client.CreateTopic(ctx, "godet-t")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	sub, err := client.CreateSubscription(ctx, "godet-s", pubsub.SubscriptionConfig{
		Topic: topic, AckDeadline: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("create sub: %v", err)
	}
	publishSync(t, topic, ctx, "drop-1", "drop-2")

	if _, err := client.DetachSubscription(ctx, "projects/"+project+"/subscriptions/godet-s"); err != nil {
		t.Fatalf("detach: %v", err)
	}

	// Unary Pull fails FAILED_PRECONDITION after detach. The SDK exposes it
	// through the generated SubscriberClient.
	pullClient := pb.NewSubscriberClient(mustGRPCConn(t, em))
	_, err = pullClient.Pull(ctx, &pb.PullRequest{
		Subscription: "projects/" + project + "/subscriptions/godet-s",
		MaxMessages:  5,
	})
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("unary pull after detach code = %v, want FailedPrecondition", status.Code(err))
	}
	recvCtx, recvCancel := context.WithTimeout(ctx, 3*time.Second)
	defer recvCancel()
	err = sub.Receive(recvCtx, func(_ context.Context, m *pubsub.Message) { m.Ack() })
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("streaming pull after detach code = %v, want FailedPrecondition", status.Code(err))
	}

	// Re-detach -> FAILED_PRECONDITION.
	_, err = client.DetachSubscription(ctx, "projects/"+project+"/subscriptions/godet-s")
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("re-detach code = %v, want FailedPrecondition", status.Code(err))
	}

	// The record survives: config still reads, detached flag set, delete works.
	cfg, err := sub.Config(ctx)
	if err != nil {
		t.Fatalf("config after detach: %v", err)
	}
	if !cfg.Detached {
		t.Errorf("detached flag = false, want true")
	}
	if err := sub.Delete(ctx); err != nil {
		t.Fatalf("delete after detach: %v", err)
	}
}

func TestPubSubRESTListsFullResources(t *testing.T) {
	em := testutil.Start(t)
	base := em.URL("/v1/projects/" + project)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client := newPubSubClient(t, em)
	topic, err := client.CreateTopic(ctx, "gorest-t")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	if _, err := client.CreateSubscription(ctx, "gorest-s", pubsub.SubscriptionConfig{
		Topic: topic, AckDeadline: 25 * time.Second,
	}); err != nil {
		t.Fatalf("create sub: %v", err)
	}
	if _, err := client.Topic("gorest-t").Update(ctx, pubsub.TopicConfigToUpdate{
		Labels: map[string]string{"env": "rest"},
	}); err != nil {
		t.Fatalf("topic update: %v", err)
	}

	resp, body := doJSON(t, http.MethodGet, base+"/topics", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("topics list: %d %s", resp.StatusCode, body)
	}
	var topics struct {
		Topics []struct {
			Name   string            `json:"name"`
			Labels map[string]string `json:"labels"`
		} `json:"topics"`
	}
	if err := json.Unmarshal(body, &topics); err != nil {
		t.Fatalf("decode topics: %v", err)
	}
	if len(topics.Topics) != 1 {
		t.Fatalf("topics = %d entries, want 1", len(topics.Topics))
	}
	tp := topics.Topics[0]
	if tp.Name != "projects/"+project+"/topics/gorest-t" {
		t.Errorf("topic name = %q, want full path", tp.Name)
	}
	if tp.Labels["env"] != "rest" {
		t.Errorf("topic labels = %v, want env=rest", tp.Labels)
	}

	resp, body = doJSON(t, http.MethodGet, base+"/subscriptions", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("subscriptions list: %d %s", resp.StatusCode, body)
	}
	var subs struct {
		Subscriptions []struct {
			Name               string            `json:"name"`
			Topic              string            `json:"topic"`
			AckDeadlineSeconds int               `json:"ackDeadlineSeconds"`
			PushConfig         map[string]any    `json:"pushConfig"`
			Labels             map[string]string `json:"labels"`
		} `json:"subscriptions"`
	}
	if err := json.Unmarshal(body, &subs); err != nil {
		t.Fatalf("decode subscriptions: %v", err)
	}
	if len(subs.Subscriptions) != 1 {
		t.Fatalf("subscriptions = %d entries, want 1", len(subs.Subscriptions))
	}
	sp := subs.Subscriptions[0]
	if sp.Name != "projects/"+project+"/subscriptions/gorest-s" {
		t.Errorf("sub name = %q, want full path", sp.Name)
	}
	if sp.Topic != "projects/"+project+"/topics/gorest-t" {
		t.Errorf("sub topic = %q, want full path", sp.Topic)
	}
	if sp.AckDeadlineSeconds != 25 {
		t.Errorf("ackDeadlineSeconds = %d, want 25", sp.AckDeadlineSeconds)
	}
	if sp.PushConfig != nil {
		t.Errorf("pushConfig = %v, want absent", sp.PushConfig)
	}
}

func TestPubSubRESTListsPaging(t *testing.T) {
	em := testutil.Start(t)
	base := em.URL("/v1/projects/" + project)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client := newPubSubClient(t, em)
	for _, name := range []string{"p0", "p1", "p2"} {
		if _, err := client.CreateTopic(ctx, name); err != nil {
			t.Fatalf("create topic %s: %v", name, err)
		}
	}

	type topicsPage struct {
		Topics []struct {
			Name string `json:"name"`
		} `json:"topics"`
		NextPageToken string `json:"nextPageToken"`
	}

	resp, body := doJSON(t, http.MethodGet, base+"/topics?pageSize=2", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("topics page 1: %d %s", resp.StatusCode, body)
	}
	var p1 topicsPage
	if err := json.Unmarshal(body, &p1); err != nil {
		t.Fatalf("decode topics page 1: %v", err)
	}
	if len(p1.Topics) != 2 {
		t.Fatalf("page 1 = %d entries, want 2", len(p1.Topics))
	}
	if p1.Topics[0].Name != "projects/"+project+"/topics/p0" {
		t.Errorf("page 1 entry 0 = %q, want p0", p1.Topics[0].Name)
	}
	if p1.Topics[1].Name != "projects/"+project+"/topics/p1" {
		t.Errorf("page 1 entry 1 = %q, want p1", p1.Topics[1].Name)
	}
	if p1.NextPageToken != "2" {
		t.Errorf("nextPageToken = %q, want \"2\"", p1.NextPageToken)
	}

	resp, body = doJSON(t, http.MethodGet, base+"/topics?pageToken=2", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("topics page 2: %d %s", resp.StatusCode, body)
	}
	var p2 topicsPage
	if err := json.Unmarshal(body, &p2); err != nil {
		t.Fatalf("decode topics page 2: %v", err)
	}
	if len(p2.Topics) != 1 {
		t.Fatalf("page 2 = %d entries, want 1", len(p2.Topics))
	}
	if p2.Topics[0].Name != "projects/"+project+"/topics/p2" {
		t.Errorf("page 2 entry = %q, want p2", p2.Topics[0].Name)
	}
	if p2.NextPageToken != "" {
		t.Errorf("nextPageToken = %q, want absent", p2.NextPageToken)
	}

	resp, body = doJSON(t, http.MethodGet, base+"/topics?pageToken=3", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("topics after end: %d %s", resp.StatusCode, body)
	}
	var p3 topicsPage
	if err := json.Unmarshal(body, &p3); err != nil {
		t.Fatalf("decode topics after end: %v", err)
	}
	if len(p3.Topics) != 0 {
		t.Errorf("topics after end = %d entries, want 0", len(p3.Topics))
	}
	if p3.NextPageToken != "" {
		t.Errorf("nextPageToken = %q, want absent", p3.NextPageToken)
	}

	resp, body = doJSON(t, http.MethodGet, base+"/topics?pageToken=4", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("topics pageToken=4 = %d, want 400: %s", resp.StatusCode, body)
	}
}

func TestPubSubRESTSubscriptionsPaging(t *testing.T) {
	em := testutil.Start(t)
	base := em.URL("/v1/projects/" + project)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client := newPubSubClient(t, em)
	topic, err := client.CreateTopic(ctx, "pag-t")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	for _, name := range []string{"pag-s0", "pag-s1", "pag-s2"} {
		if _, err := client.CreateSubscription(ctx, name, pubsub.SubscriptionConfig{Topic: topic}); err != nil {
			t.Fatalf("create sub %s: %v", name, err)
		}
	}

	type subsPage struct {
		Subscriptions []struct {
			Name string `json:"name"`
		} `json:"subscriptions"`
		NextPageToken string `json:"nextPageToken"`
	}

	resp, body := doJSON(t, http.MethodGet, base+"/subscriptions?pageSize=2", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("subscriptions page 1: %d %s", resp.StatusCode, body)
	}
	var p1 subsPage
	if err := json.Unmarshal(body, &p1); err != nil {
		t.Fatalf("decode subscriptions page 1: %v", err)
	}
	if len(p1.Subscriptions) != 2 {
		t.Fatalf("page 1 = %d entries, want 2", len(p1.Subscriptions))
	}
	if p1.Subscriptions[0].Name != "projects/"+project+"/subscriptions/pag-s0" {
		t.Errorf("page 1 entry 0 = %q, want pag-s0", p1.Subscriptions[0].Name)
	}
	if p1.NextPageToken != "2" {
		t.Errorf("nextPageToken = %q, want \"2\"", p1.NextPageToken)
	}

	resp, body = doJSON(t, http.MethodGet, base+"/subscriptions?pageToken=2", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("subscriptions page 2: %d %s", resp.StatusCode, body)
	}
	var p2 subsPage
	if err := json.Unmarshal(body, &p2); err != nil {
		t.Fatalf("decode subscriptions page 2: %v", err)
	}
	if len(p2.Subscriptions) != 1 {
		t.Fatalf("page 2 = %d entries, want 1", len(p2.Subscriptions))
	}
	if p2.Subscriptions[0].Name != "projects/"+project+"/subscriptions/pag-s2" {
		t.Errorf("page 2 entry = %q, want pag-s2", p2.Subscriptions[0].Name)
	}
	if p2.NextPageToken != "" {
		t.Errorf("nextPageToken = %q, want absent", p2.NextPageToken)
	}

	resp, body = doJSON(t, http.MethodGet, base+"/subscriptions?pageToken=3", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("subscriptions after end: %d %s", resp.StatusCode, body)
	}
	var p3 subsPage
	if err := json.Unmarshal(body, &p3); err != nil {
		t.Fatalf("decode subscriptions after end: %v", err)
	}
	if len(p3.Subscriptions) != 0 {
		t.Errorf("subscriptions after end = %d entries, want 0", len(p3.Subscriptions))
	}
	if p3.NextPageToken != "" {
		t.Errorf("nextPageToken = %q, want absent", p3.NextPageToken)
	}

	resp, body = doJSON(t, http.MethodGet, base+"/subscriptions?pageToken=4", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("subscriptions pageToken=4 = %d, want 400: %s", resp.StatusCode, body)
	}
}

func TestPubSubRESTSnapshotsPagingAndCrossSurface(t *testing.T) {
	em := testutil.Start(t)
	base := em.URL("/v1/projects/" + project)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := newPubSubClient(t, em)
	topic, err := client.CreateTopic(ctx, "gosnaprest-t")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	if _, err := client.CreateSubscription(ctx, "gosnaprest-s", pubsub.SubscriptionConfig{Topic: topic}); err != nil {
		t.Fatalf("create sub: %v", err)
	}

	// Create two snapshots via REST, one via gRPC.
	for _, id := range []string{"gosnaprest-b", "gosnaprest-a"} {
		resp, body := doJSON(t, http.MethodPut, base+"/snapshots/"+id, map[string]any{
			"subscription": "projects/" + project + "/subscriptions/gosnaprest-s",
			"labels":       map[string]string{"src": "rest"},
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("REST create %s: %d %s", id, resp.StatusCode, body)
		}
		var created struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(body, &created); err != nil {
			t.Fatalf("decode create: %v", err)
		}
		if created.Name != "projects/"+project+"/snapshots/"+id {
			t.Errorf("created name = %q, want full path", created.Name)
		}
	}
	subc := pb.NewSubscriberClient(mustGRPCConn(t, em))
	if _, err := subc.CreateSnapshot(ctx, &pb.CreateSnapshotRequest{
		Name:         "projects/" + project + "/snapshots/gosnaprest-grpc",
		Subscription: "projects/" + project + "/subscriptions/gosnaprest-s",
	}); err != nil {
		t.Fatalf("gRPC create: %v", err)
	}

	// Sorted list with paging: pageSize=2 returns the first two and a token.
	resp, body := doJSON(t, http.MethodGet, base+"/snapshots?pageSize=2", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("snapshots list: %d %s", resp.StatusCode, body)
	}
	var page1 struct {
		Snapshots []struct {
			Name string `json:"name"`
		} `json:"snapshots"`
		NextPageToken string `json:"nextPageToken"`
	}
	if err := json.Unmarshal(body, &page1); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(page1.Snapshots) != 2 || page1.NextPageToken == "" {
		t.Fatalf("page1 = %d snaps token %q, want 2 and a token", len(page1.Snapshots), page1.NextPageToken)
	}
	if page1.Snapshots[0].Name >= page1.Snapshots[1].Name {
		t.Errorf("page1 not sorted: %q >= %q", page1.Snapshots[0].Name, page1.Snapshots[1].Name)
	}
	resp, body = doJSON(t, http.MethodGet, base+"/snapshots?pageToken="+page1.NextPageToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("snapshots page2: %d %s", resp.StatusCode, body)
	}
	var page2 struct {
		Snapshots []struct {
			Name string `json:"name"`
		} `json:"snapshots"`
		NextPageToken string `json:"nextPageToken"`
	}
	if err := json.Unmarshal(body, &page2); err != nil {
		t.Fatalf("decode page2: %v", err)
	}
	if len(page2.Snapshots) != 1 || page2.NextPageToken != "" {
		t.Errorf("page2 = %d snaps token %q, want 1 and empty", len(page2.Snapshots), page2.NextPageToken)
	}
	if page1.Snapshots[1].Name >= page2.Snapshots[0].Name {
		t.Errorf("pages not sorted across boundary")
	}

	// Cross-surface: REST-created snapshot is visible over gRPC and vice versa.
	snapResp, snapBody := doJSON(t, http.MethodGet, base+"/snapshots/gosnaprest-grpc", nil)
	if snapResp.StatusCode != http.StatusOK {
		t.Fatalf("REST GET of gRPC snapshot: %d %s", snapResp.StatusCode, snapBody)
	}
	sc, err := subc.GetSnapshot(ctx, &pb.GetSnapshotRequest{
		Snapshot: "projects/" + project + "/snapshots/gosnaprest-b",
	})
	if err != nil {
		t.Fatalf("gRPC GET of REST snapshot: %v", err)
	}
	if sc.Name != "projects/"+project+"/snapshots/gosnaprest-b" {
		t.Errorf("gRPC name = %q, want full path", sc.Name)
	}
	var grpcSeen []string
	snapIt := client.Snapshots(ctx)
	for {
		next, err := snapIt.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			t.Fatalf("snapshots iterator: %v", err)
		}
		grpcSeen = append(grpcSeen, next.ID())
	}
	if len(grpcSeen) != 3 {
		t.Errorf("gRPC iterator saw %v, want 3 snapshots", grpcSeen)
	}

	// PATCH labels-only round-trips; other fields stay.
	resp, body = doJSON(t, http.MethodPatch, base+"/snapshots/gosnaprest-b", map[string]any{
		"snapshot":   map[string]any{"labels": map[string]string{"k": "v"}},
		"updateMask": "labels",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH: %d %s", resp.StatusCode, body)
	}
	var patched struct {
		Name   string            `json:"name"`
		Labels map[string]string `json:"labels"`
	}
	if err := json.Unmarshal(body, &patched); err != nil {
		t.Fatalf("decode patch: %v", err)
	}
	if patched.Labels["k"] != "v" {
		t.Errorf("patched labels = %v, want k=v", patched.Labels)
	}

	// DELETE then GET 404.
	resp, _ = doJSON(t, http.MethodDelete, base+"/snapshots/gosnaprest-b", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE: %d", resp.StatusCode)
	}
	resp, body = doJSON(t, http.MethodGet, base+"/snapshots/gosnaprest-b", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET after delete = %d %s, want 404", resp.StatusCode, body)
	}
	// Delete again: 404.
	resp, _ = doJSON(t, http.MethodDelete, base+"/snapshots/gosnaprest-b", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("second DELETE = %d, want 404", resp.StatusCode)
	}
}

func TestPubSubRESTSnapshotsCollectionErrors(t *testing.T) {
	em := testutil.Start(t)
	base := em.URL("/v1/projects/" + project)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := newPubSubClient(t, em)

	// Each project gets a topic and a subscription to hang snapshots on.
	topic, err := client.CreateTopic(ctx, "gosnapcoll-t")
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	if _, err := client.CreateSubscription(ctx, "gosnapcoll-s", pubsub.SubscriptionConfig{Topic: topic}); err != nil {
		t.Fatalf("create sub: %v", err)
	}
	for _, id := range []string{"gosnapcoll-b", "gosnapcoll-a"} {
		resp, body := doJSON(t, http.MethodPut, base+"/snapshots/"+id, map[string]any{
			"subscription": "projects/" + project + "/subscriptions/gosnapcoll-s",
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("REST create %s: %d %s", id, resp.StatusCode, body)
		}
	}

	// PUT on the bare collection route: 405.
	for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		resp, _ := doJSON(t, method, base+"/snapshots", map[string]any{
			"subscription": "projects/" + project + "/subscriptions/gosnapcoll-s",
		})
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s on bare collection = %d, want 405", method, resp.StatusCode)
		}
	}

	// Invalid pageToken: 400.
	resp, body := doJSON(t, http.MethodGet, base+"/snapshots?pageToken=abc", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("pageToken=abc = %d, want 400 (%s)", resp.StatusCode, body)
	}

	// pageToken equal to the snapshot count: 200 empty list, no token.
	resp, body = doJSON(t, http.MethodGet, base+"/snapshots?pageToken=2", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pageToken=2 = %d %s, want 200", resp.StatusCode, body)
	}
	var empty struct {
		Snapshots []struct {
			Name string `json:"name"`
		} `json:"snapshots"`
		NextPageToken string `json:"nextPageToken"`
	}
	if err := json.Unmarshal(body, &empty); err != nil {
		t.Fatalf("decode empty page: %v", err)
	}
	if len(empty.Snapshots) != 0 {
		t.Errorf("pageToken=2 returned %d snapshots, want 0", len(empty.Snapshots))
	}
	if empty.NextPageToken != "" {
		t.Errorf("nextPageToken = %q, want absent", empty.NextPageToken)
	}

	// pageToken beyond the count: 400.
	resp, _ = doJSON(t, http.MethodGet, base+"/snapshots?pageToken=3", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("pageToken=3 = %d, want 400", resp.StatusCode)
	}

	// Two projects: each list returns only its own snapshots.
	other := "other-project"
	otherBase := em.URL("/v1/projects/" + other)
	resp, body = doJSON(t, http.MethodPut, otherBase+"/topics/gosnapcoll-other-t", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("other topic: %d %s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodPut, otherBase+"/subscriptions/gosnapcoll-other-s", map[string]any{
		"topic": "projects/" + other + "/topics/gosnapcoll-other-t",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("other sub: %d %s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, http.MethodPut, otherBase+"/snapshots/gosnapcoll-other-snap", map[string]any{
		"subscription": "projects/" + other + "/subscriptions/gosnapcoll-other-s",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("other snapshot: %d %s", resp.StatusCode, body)
	}

	resp, body = doJSON(t, http.MethodGet, base+"/snapshots", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("local list: %d %s", resp.StatusCode, body)
	}
	var local struct {
		Snapshots []struct {
			Name string `json:"name"`
		} `json:"snapshots"`
	}
	if err := json.Unmarshal(body, &local); err != nil {
		t.Fatalf("decode local list: %v", err)
	}
	for _, s := range local.Snapshots {
		if strings.HasPrefix(s.Name, "projects/"+other+"/") {
			t.Errorf("local list leaked %q", s.Name)
		}
	}
	if len(local.Snapshots) != 2 {
		t.Errorf("local list = %d snapshots, want 2", len(local.Snapshots))
	}

	resp, body = doJSON(t, http.MethodGet, otherBase+"/snapshots", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("other list: %d %s", resp.StatusCode, body)
	}
	var otherList struct {
		Snapshots []struct {
			Name string `json:"name"`
		} `json:"snapshots"`
	}
	if err := json.Unmarshal(body, &otherList); err != nil {
		t.Fatalf("decode other list: %v", err)
	}
	if len(otherList.Snapshots) != 1 || otherList.Snapshots[0].Name != "projects/"+other+"/snapshots/gosnapcoll-other-snap" {
		t.Errorf("other list = %v, want only gosnapcoll-other-snap", otherList.Snapshots)
	}
}

func mustGRPCConn(t *testing.T, em *testutil.Emulator) *grpc.ClientConn {
	t.Helper()
	conn, err := grpc.NewClient(em.Host, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestPubSubGRPCListPaging(t *testing.T) {
	em := testutil.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn := mustGRPCConn(t, em)
	pubc := pb.NewPublisherClient(conn)
	subc := pb.NewSubscriberClient(conn)

	for _, name := range []string{"gp-t0", "gp-t1", "gp-t2"} {
		if _, err := pubc.CreateTopic(ctx, &pb.Topic{Name: "projects/" + project + "/topics/" + name}); err != nil {
			t.Fatalf("create topic %s: %v", name, err)
		}
	}
	for _, name := range []string{"gp-s0", "gp-s1", "gp-s2"} {
		if _, err := subc.CreateSubscription(ctx, &pb.Subscription{
			Name:  "projects/" + project + "/subscriptions/" + name,
			Topic: "projects/" + project + "/topics/gp-t0",
		}); err != nil {
			t.Fatalf("create sub %s: %v", name, err)
		}
	}
	for _, name := range []string{"gp-n0", "gp-n1"} {
		if _, err := subc.CreateSnapshot(ctx, &pb.CreateSnapshotRequest{
			Name:         "projects/" + project + "/snapshots/" + name,
			Subscription: "projects/" + project + "/subscriptions/gp-s0",
		}); err != nil {
			t.Fatalf("create snapshot %s: %v", name, err)
		}
	}

	t.Run("topic subscriptions", func(t *testing.T) {
		resp, err := pubc.ListTopicSubscriptions(ctx, &pb.ListTopicSubscriptionsRequest{
			Topic:    "projects/" + project + "/topics/gp-t0",
			PageSize: 2,
		})
		if err != nil {
			t.Fatalf("list page 1: %v", err)
		}
		if len(resp.Subscriptions) != 2 || resp.NextPageToken != "2" {
			t.Fatalf("page 1 = %d entries, token %q; want 2 entries, token \"2\"", len(resp.Subscriptions), resp.NextPageToken)
		}
		resp, err = pubc.ListTopicSubscriptions(ctx, &pb.ListTopicSubscriptionsRequest{
			Topic:     "projects/" + project + "/topics/gp-t0",
			PageToken: resp.NextPageToken,
		})
		if err != nil {
			t.Fatalf("list page 2: %v", err)
		}
		if len(resp.Subscriptions) != 1 || resp.NextPageToken != "" {
			t.Fatalf("page 2 = %d entries, token %q; want 1 entry, no token", len(resp.Subscriptions), resp.NextPageToken)
		}
		resp, err = pubc.ListTopicSubscriptions(ctx, &pb.ListTopicSubscriptionsRequest{
			Topic:     "projects/" + project + "/topics/gp-t0",
			PageToken: "3",
		})
		if err != nil {
			t.Fatalf("list at end: %v", err)
		}
		if len(resp.Subscriptions) != 0 || resp.NextPageToken != "" {
			t.Fatalf("at end = %d entries, token %q; want empty page, no token", len(resp.Subscriptions), resp.NextPageToken)
		}
	})

	t.Run("topic snapshots", func(t *testing.T) {
		resp, err := pubc.ListTopicSnapshots(ctx, &pb.ListTopicSnapshotsRequest{
			Topic:    "projects/" + project + "/topics/gp-t0",
			PageSize: 1,
		})
		if err != nil {
			t.Fatalf("list page 1: %v", err)
		}
		if len(resp.Snapshots) != 1 || resp.NextPageToken != "1" {
			t.Fatalf("page 1 = %d entries, token %q; want 1 entry, token \"1\"", len(resp.Snapshots), resp.NextPageToken)
		}
	})

	t.Run("project subscriptions and snapshots", func(t *testing.T) {
		subs, err := subc.ListSubscriptions(ctx, &pb.ListSubscriptionsRequest{
			Project:  "projects/" + project,
			PageSize: 2,
		})
		if err != nil {
			t.Fatalf("list subs page 1: %v", err)
		}
		if len(subs.Subscriptions) != 2 || subs.NextPageToken != "2" {
			t.Fatalf("subs page 1 = %d entries, token %q; want 2 entries, token \"2\"", len(subs.Subscriptions), subs.NextPageToken)
		}
		snaps, err := subc.ListSnapshots(ctx, &pb.ListSnapshotsRequest{
			Project:  "projects/" + project,
			PageSize: 1,
		})
		if err != nil {
			t.Fatalf("list snapshots page 1: %v", err)
		}
		if len(snaps.Snapshots) != 1 || snaps.NextPageToken != "1" {
			t.Fatalf("snapshots page 1 = %d entries, token %q; want 1 entry, token \"1\"", len(snaps.Snapshots), snaps.NextPageToken)
		}
	})

	t.Run("invalid arguments", func(t *testing.T) {
		cases := []struct {
			name string
			req  *pb.ListTopicSubscriptionsRequest
		}{
			{"pageSize over cap", &pb.ListTopicSubscriptionsRequest{Topic: "projects/" + project + "/topics/gp-t0", PageSize: 1001}},
			{"pageSize negative", &pb.ListTopicSubscriptionsRequest{Topic: "projects/" + project + "/topics/gp-t0", PageSize: -1}},
			{"pageToken not a number", &pb.ListTopicSubscriptionsRequest{Topic: "projects/" + project + "/topics/gp-t0", PageToken: "abc"}},
			{"pageToken past end", &pb.ListTopicSubscriptionsRequest{Topic: "projects/" + project + "/topics/gp-t0", PageToken: "4"}},
		}
		for _, tc := range cases {
			if _, err := pubc.ListTopicSubscriptions(ctx, tc.req); status.Code(err) != codes.InvalidArgument {
				t.Errorf("%s: code = %v, want InvalidArgument", tc.name, status.Code(err))
			}
		}
	})
}

func TestPubSubGRPCModifyPushConfigValidation(t *testing.T) {
	em := testutil.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn := mustGRPCConn(t, em)
	pubc := pb.NewPublisherClient(conn)
	subc := pb.NewSubscriberClient(conn)

	topic := "projects/" + project + "/topics/mpc-t"
	sub := "projects/" + project + "/subscriptions/mpc-s"
	if _, err := pubc.CreateTopic(ctx, &pb.Topic{Name: topic}); err != nil {
		t.Fatalf("create topic: %v", err)
	}
	if _, err := subc.CreateSubscription(ctx, &pb.Subscription{Name: sub, Topic: topic}); err != nil {
		t.Fatalf("create sub: %v", err)
	}

	// An empty pushConfig drives the subscription to pull.
	if _, err := subc.ModifyPushConfig(ctx, &pb.ModifyPushConfigRequest{
		Subscription: sub,
		PushConfig:   &pb.PushConfig{},
	}); err != nil {
		t.Fatalf("empty pushConfig: %v", err)
	}
	got, err := subc.GetSubscription(ctx, &pb.GetSubscriptionRequest{Subscription: sub})
	if err != nil {
		t.Fatalf("get sub: %v", err)
	}
	if got.GetPushConfig() != nil && got.GetPushConfig().GetPushEndpoint() != "" {
		t.Errorf("pushConfig = %v, want cleared", got.GetPushConfig())
	}

	// A pushConfig with fields but no endpoint is INVALID_ARGUMENT.
	if _, err := subc.ModifyPushConfig(ctx, &pb.ModifyPushConfigRequest{
		Subscription: sub,
		PushConfig:   &pb.PushConfig{Attributes: map[string]string{"k": "v"}},
	}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("attributes without endpoint: code = %v, want InvalidArgument", status.Code(err))
	}

	// A set endpoint replaces the push config.
	if _, err := subc.ModifyPushConfig(ctx, &pb.ModifyPushConfigRequest{
		Subscription: sub,
		PushConfig:   &pb.PushConfig{PushEndpoint: "https://example.com/hook"},
	}); err != nil {
		t.Fatalf("endpoint pushConfig: %v", err)
	}
	got, err = subc.GetSubscription(ctx, &pb.GetSubscriptionRequest{Subscription: sub})
	if err != nil {
		t.Fatalf("get sub: %v", err)
	}
	if got.GetPushConfig().GetPushEndpoint() != "https://example.com/hook" {
		t.Errorf("pushEndpoint = %q, want https://example.com/hook", got.GetPushConfig().GetPushEndpoint())
	}
}
