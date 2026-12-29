package models

import (
	"errors"
	"testing"

	"github.com/mynaparrot/plugnmeet-protocol/plugnmeet"
	"github.com/mynaparrot/plugnmeet-server/pkg/config"
	"github.com/sirupsen/logrus"
)

// The empty-SID guard fires before any dependency is used, so a logger-only
// model is enough to pin the client-facing mapping.
func TestDispatchRecorderTaskRequiresRoomSid(t *testing.T) {
	m := &RecordingModel{logger: logrus.NewEntry(logrus.New())}

	err := m.DispatchRecorderTask(&plugnmeet.RecordingReq{Task: plugnmeet.RecordingTasks_STOP})
	if !errors.Is(err, config.ErrRecordingRoomSidRequired) {
		t.Fatalf("expected room-sid-required, got %v", err)
	}
}

func TestAppendRecorderQuery(t *testing.T) {
	tests := []struct {
		name string
		req  *plugnmeet.RecordingReq
		want string
	}{
		{
			name: "unset template and custom design",
			req:  &plugnmeet.RecordingReq{Task: plugnmeet.RecordingTasks_START_RECORDING},
			want: "token",
		},
		{
			name: "empty template",
			req: &plugnmeet.RecordingReq{
				Task:               plugnmeet.RecordingTasks_START_RECORDING,
				RecorderBotOptions: &plugnmeet.RecorderBotOptions{TemplateId: new("")},
			},
			want: "token",
		},
		{
			name: "escaped template",
			req: &plugnmeet.RecordingReq{
				Task:               plugnmeet.RecordingTasks_START_RECORDING,
				RecorderBotOptions: &plugnmeet.RecorderBotOptions{TemplateId: new("tpl/a b")},
			},
			want: "token&template=tpl%2Fa+b",
		},
		{
			name: "template with custom design",
			req: &plugnmeet.RecordingReq{
				Task:               plugnmeet.RecordingTasks_START_RECORDING,
				CustomDesign:       new("bg image"),
				RecorderBotOptions: &plugnmeet.RecorderBotOptions{TemplateId: new("stage 1")},
			},
			want: "token&custom_design=bg+image&template=stage+1",
		},
		{
			name: "rtmp includes template",
			req: &plugnmeet.RecordingReq{
				Task:               plugnmeet.RecordingTasks_START_RTMP,
				RecorderBotOptions: &plugnmeet.RecorderBotOptions{TemplateId: new("stage")},
			},
			want: "token&template=stage",
		},
	}
	logger := logrus.NewEntry(logrus.New())

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := appendRecorderQuery("token", tt.req, logger); got != tt.want {
				t.Fatalf("appendRecorderQuery() = %q, want %q", got, tt.want)
			}
		})
	}
}
