package natsservice

import (
	"reflect"
	"testing"

	"github.com/mynaparrot/plugnmeet-server/pkg/config"
	"github.com/nats-io/nats.go/jetstream"
)

func newTestNatsServiceForJsStream() *NatsService {
	return &NatsService{
		app: &config.AppConfig{
			NatsInfo: config.NatsInfo{
				RoomStreamName: "room-stream",
				NumReplicas:    1,
				Subjects: config.NatsSubjects{
					SystemJsWorker: "sysJs",
					SystemPublic:   "sysPublic",
					SystemPrivate:  "sysPrivate",
				},
			},
		},
	}
}

func TestUserConsumerConfig(t *testing.T) {
	s := newTestNatsServiceForJsStream()

	approved := s.userConsumerConfig("room1", "user1", false)
	if approved.Durable != "room1_user1" {
		t.Fatalf("unexpected durable: %q", approved.Durable)
	}
	if approved.DeliverSubject != "_INBOX.room1.user1.events" {
		t.Fatalf("unexpected deliver subject: %q", approved.DeliverSubject)
	}
	if approved.DeliverPolicy != jetstream.DeliverNewPolicy {
		t.Fatalf("unexpected deliver policy: %v", approved.DeliverPolicy)
	}
	if approved.AckPolicy != jetstream.AckNonePolicy {
		t.Fatalf("unexpected ack policy: %v", approved.AckPolicy)
	}
	if approved.AckWait != 0 || approved.MaxDeliver != 0 || approved.MaxAckPending != 0 {
		t.Fatalf("expected no redelivery/ack settings, got ack wait=%v max deliver=%d max ack pending=%d", approved.AckWait, approved.MaxDeliver, approved.MaxAckPending)
	}
	wantApprovedFilters := []string{"sysPublic.room1.>", "sysPrivate.room1.user1.>"}
	if !reflect.DeepEqual(approved.FilterSubjects, wantApprovedFilters) {
		t.Fatalf("unexpected approved filters: %#v", approved.FilterSubjects)
	}

	waiting := s.userConsumerConfig("room1", "user1", true)
	wantWaitingFilters := []string{"sysPrivate.room1.user1.>"}
	if !reflect.DeepEqual(waiting.FilterSubjects, wantWaitingFilters) {
		t.Fatalf("unexpected waiting filters: %#v", waiting.FilterSubjects)
	}
	if waiting.DeliverSubject != approved.DeliverSubject || waiting.AckPolicy != jetstream.AckNonePolicy {
		t.Fatalf("waiting consumer should use the same push subject and AckNone: %#v", waiting)
	}
}

func TestSystemJsWorkerStreamConfigNoAck(t *testing.T) {
	s := newTestNatsServiceForJsStream()
	cfg := s.systemJsWorkerStreamConfig()

	if !cfg.NoAck {
		t.Fatal("expected system worker stream NoAck to be true")
	}
	if cfg.Retention != jetstream.WorkQueuePolicy {
		t.Fatalf("unexpected retention: %v", cfg.Retention)
	}
	wantSubjects := []string{"sysJs.*.*"}
	if !reflect.DeepEqual(cfg.Subjects, wantSubjects) {
		t.Fatalf("unexpected subjects: %#v", cfg.Subjects)
	}
}
