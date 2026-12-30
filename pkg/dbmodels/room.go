package dbmodels

import (
	"time"

	"github.com/mynaparrot/plugnmeet-server/pkg/config"
)

type RoomInfo struct {
	// ID is an auto-increment primary key; the explicit integer type keeps
	// existing INT columns on MySQL/MariaDB and becomes INTEGER on SQLite,
	// which is required for rowid auto-assignment.
	ID                 uint64     `gorm:"column:id;type:integer;primarykey;autoIncrement"`
	RoomTitle          string     `gorm:"column:room_title;type:varchar(255);not null;default:''"`
	RoomId             string     `gorm:"column:roomId;type:varchar(255);not null;index:idx_room_info_room_id"`
	Sid                string     `gorm:"column:sid;type:varchar(64);not null;uniqueIndex:sid"`
	JoinedParticipants int64      `gorm:"column:joined_participants;type:bigint;not null;default:0"`
	IsRunning          int        `gorm:"column:is_running;type:integer;not null;default:0;index:idx_room_info_room_id"`
	IsRecording        int        `gorm:"column:is_recording;type:integer;not null;default:0"`
	RecorderID         string     `gorm:"column:recorder_id;type:varchar(36);not null;default:''"`
	IsActiveRtmp       int        `gorm:"column:is_active_rtmp;type:integer;not null;default:0"`
	RtmpNodeID         string     `gorm:"column:rtmp_node_id;type:varchar(36);not null;default:''"`
	WebhookUrl         string     `gorm:"column:webhook_url;type:varchar(255);not null;default:''"`
	IsBreakoutRoom     int        `gorm:"column:is_breakout_room;type:integer;not null;default:0"`
	ParentRoomID       string     `gorm:"column:parent_room_id;type:varchar(255);not null;default:''"`
	CreationTime       int64      `gorm:"column:creation_time;type:bigint;not null;autoCreateTime"`
	Created            time.Time  `gorm:"column:created;type:timestamp;not null;default:current_timestamp"`
	Ended              *time.Time `gorm:"column:ended;type:timestamp"`
	Modified           time.Time  `gorm:"column:modified;type:timestamp;not null;default:current_timestamp;autoUpdateTime"`
}

func (t *RoomInfo) TableName() string {
	return config.FormatDBTable("room_info")
}

const zeroDatetime = "0000-00-00 00:00:00"

func (t *RoomInfo) EndedAt() (time.Time, bool) {
	if t.Ended == nil || t.Ended.IsZero() {
		return time.Time{}, false
	}
	return *t.Ended, true
}

func (t *RoomInfo) FormatEnded(layout string) string {
	if endedAt, ok := t.EndedAt(); ok {
		return endedAt.Format(layout)
	}
	return zeroDatetime
}

func (t *RoomInfo) EndedUnix() int64 {
	if endedAt, ok := t.EndedAt(); ok {
		return endedAt.Unix()
	}
	return 0
}

func (t *RoomInfo) EndedUnixMilli() int64 {
	if endedAt, ok := t.EndedAt(); ok {
		return endedAt.UnixMilli()
	}
	return 0
}
