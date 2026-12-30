package dbmodels

import (
	"github.com/mynaparrot/plugnmeet-server/pkg/config"
)

type Analytics struct {
	// ID is an auto-increment primary key; the explicit integer type keeps
	// existing INT columns on MySQL/MariaDB and becomes INTEGER on SQLite,
	// which is required for rowid auto-assignment.
	ID               uint64  `gorm:"column:id;type:integer;primarykey;autoIncrement"`
	RoomTableID      uint64  `gorm:"column:room_table_id;type:integer;not null;uniqueIndex:idx_room_table_id"`
	RoomID           string  `gorm:"column:room_id;type:varchar(255);not null;index:idx_analytics_room_id"`
	FileID           string  `gorm:"column:file_id;type:varchar(255);not null;uniqueIndex:idx_file_id"`
	FileName         string  `gorm:"column:file_name;type:varchar(255);not null"`
	FileSize         float64 `gorm:"column:file_size;type:double precision;not null"`
	RoomCreationTime int64   `gorm:"column:room_creation_time;type:bigint;not null"`
	CreationTime     int64   `gorm:"column:creation_time;type:bigint;autoCreateTime;not null"`

	RoomInfo RoomInfo `gorm:"foreignKey:room_table_id;references:id;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT"`
}

func (t *Analytics) TableName() string {
	return config.FormatDBTable("room_analytics")
}
