package models

import (
	"errors"
	"testing"
	"time"

	"github.com/mynaparrot/plugnmeet-protocol/plugnmeet"
	"github.com/mynaparrot/plugnmeet-server/pkg/config"
	natsservice "github.com/mynaparrot/plugnmeet-server/pkg/services/nats"
	"github.com/sirupsen/logrus"
	"google.golang.org/protobuf/encoding/protojson"
)

func newRoomFeaturesTestModel(t *testing.T, meta *plugnmeet.RoomMetadata) (*RoomModel, *memoryJetStream) {
	t.Helper()

	raw, err := protojson.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal room metadata: %v", err)
	}
	js := &memoryJetStream{
		entries: map[string][]byte{natsservice.RoomInfoKeyPrefix + natsservice.RoomMetadataKey: raw},
	}
	ttl := 2 * time.Hour
	logger := logrus.New()
	nats := natsservice.New(natsservice.Args{
		Ctx:    memoryJetStreamContext(t),
		App:    &config.AppConfig{NatsInfo: config.NatsInfo{DefaultTTL: &ttl}},
		Js:     js,
		Logger: logger,
	})

	return &RoomModel{natsService: nats, logger: logger.WithField("model", "room")}, js
}

func TestUpdateRoomTemplateAppliesAndBumpsRevision(t *testing.T) {
	tests := []struct {
		name             string
		meta             *plugnmeet.RoomMetadata
		wantLockForUsers bool
	}{
		{
			name: "same template refreshes revision and keeps lock",
			meta: &plugnmeet.RoomMetadata{RoomFeatures: &plugnmeet.RoomCreateFeatures{
				TemplateFeatures: &plugnmeet.TemplateFeatures{
					TemplateId:   "stage",
					LockForUsers: true,
					Revision:     7,
				},
			}},
			wantLockForUsers: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, js := newRoomFeaturesTestModel(t, tt.meta)
			req := &plugnmeet.UpdateRoomTemplateReq{RoomId: "room-1", TemplateId: "stage"}

			before := uint64(time.Now().UnixMilli())
			code, err := m.UpdateRoomTemplate(req)
			after := uint64(time.Now().UnixMilli())
			if err != nil || code != plugnmeet.StatusCode_SUCCESS {
				t.Fatalf("UpdateRoomTemplate = (%v, %v), want success", code, err)
			}

			got := storedRoomMetadata(t, js).GetRoomFeatures().GetTemplateFeatures()
			if got == nil {
				t.Fatal("TemplateFeatures is nil")
			}
			if got.GetTemplateId() != "stage" {
				t.Fatalf("template_id = %q, want stage", got.GetTemplateId())
			}
			if got.GetLockForUsers() != tt.wantLockForUsers {
				t.Fatalf("lock_for_users = %v, want %v", got.GetLockForUsers(), tt.wantLockForUsers)
			}
			if got.GetRevision() < before || got.GetRevision() > after {
				t.Fatalf("revision = %d, want server time between %d and %d", got.GetRevision(), before, after)
			}
		})
	}
}

func TestUpdateRoomTemplateRejectsDisabled(t *testing.T) {
	meta := &plugnmeet.RoomMetadata{RoomFeatures: &plugnmeet.RoomCreateFeatures{
		TemplateFeatures: &plugnmeet.TemplateFeatures{
			TemplateId:           "old",
			DisableRuntimeChange: true,
			LockForUsers:         true,
			Revision:             7,
		},
	}}
	m, js := newRoomFeaturesTestModel(t, meta)

	code, err := m.UpdateRoomTemplate(&plugnmeet.UpdateRoomTemplateReq{RoomId: "room-1", TemplateId: "new"})
	if !errors.Is(err, config.ErrRoomTemplateDisabled) {
		t.Fatalf("err = %v, want %v", err, config.ErrRoomTemplateDisabled)
	}
	if code != plugnmeet.StatusCode_PERMISSION_DENIED {
		t.Fatalf("status code = %v, want %v", code, plugnmeet.StatusCode_PERMISSION_DENIED)
	}

	got := storedRoomMetadata(t, js).GetRoomFeatures().GetTemplateFeatures()
	if got.GetTemplateId() != "old" || got.GetRevision() != 7 || !got.GetLockForUsers() || !got.GetDisableRuntimeChange() {
		t.Fatalf("TemplateFeatures changed after rejection: %+v", got)
	}
}

func TestUpdateRoomTemplateRejectsBlankTemplateId(t *testing.T) {
	tests := []struct {
		name       string
		templateId string
	}{
		{name: "empty template id", templateId: ""},
		{name: "whitespace-only template id", templateId: " \t\n "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta := &plugnmeet.RoomMetadata{RoomFeatures: &plugnmeet.RoomCreateFeatures{
				TemplateFeatures: &plugnmeet.TemplateFeatures{
					TemplateId:   "old",
					LockForUsers: true,
					Revision:     7,
				},
			}}
			m, js := newRoomFeaturesTestModel(t, meta)

			code, err := m.UpdateRoomTemplate(&plugnmeet.UpdateRoomTemplateReq{RoomId: "room-1", TemplateId: tt.templateId})
			if !errors.Is(err, config.ErrRoomInvalidRequest) {
				t.Fatalf("err = %v, want %v", err, config.ErrRoomInvalidRequest)
			}
			if code != plugnmeet.StatusCode_INVALID_PARAMETERS {
				t.Fatalf("status code = %v, want %v", code, plugnmeet.StatusCode_INVALID_PARAMETERS)
			}

			if writes := js.revision.Load(); writes != 0 {
				t.Fatalf("metadata was written %d time(s), want no update", writes)
			}
			got := storedRoomMetadata(t, js).GetRoomFeatures().GetTemplateFeatures()
			if got.GetTemplateId() != "old" || got.GetRevision() != 7 || !got.GetLockForUsers() {
				t.Fatalf("TemplateFeatures changed after rejection: %+v", got)
			}
		})
	}
}
