package dbservice

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/mynaparrot/plugnmeet-server/pkg/dbmodels"
	"github.com/sirupsen/logrus"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func newRoomModifyTestEnv(t *testing.T) (*DatabaseService, *gorm.DB) {
	t.Helper()

	dsn := "file:" + filepath.Join(t.TempDir(), "room_modify_test.db") + "?_foreign_keys=on"
	gdb, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}

	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("failed to get sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})

	if err := gdb.AutoMigrate(&dbmodels.RoomInfo{}, &dbmodels.Recording{}, &dbmodels.RoomArtifact{}, &dbmodels.Analytics{}); err != nil {
		t.Fatalf("failed to migrate models: %v", err)
	}

	logger := logrus.New()
	logger.SetLevel(logrus.PanicLevel)

	return New(Args{Ctx: context.Background(), Db: gdb, Logger: logger}), gdb
}

func readJoinedParticipants(t *testing.T, gdb *gorm.DB, sid string) int64 {
	t.Helper()

	var room dbmodels.RoomInfo
	if err := gdb.Where("sid = ?", sid).Take(&room).Error; err != nil {
		t.Fatalf("failed to read room %q: %v", sid, err)
	}
	return room.JoinedParticipants
}

func TestIncrementOrDecrementNumParticipantsOnSQLite(t *testing.T) {
	ds, gdb := newRoomModifyTestEnv(t)

	room := &dbmodels.RoomInfo{
		RoomId:             "room-1",
		Sid:                "sid-1",
		JoinedParticipants: 0,
		IsRunning:          1,
	}
	if err := gdb.Create(room).Error; err != nil {
		t.Fatalf("failed to create room: %v", err)
	}

	// increment from 0 -> 1
	if _, err := ds.IncrementOrDecrementNumParticipants("sid-1", "+"); err != nil {
		t.Fatalf("increment from 0 failed: %v", err)
	}
	if got := readJoinedParticipants(t, gdb, "sid-1"); got != 1 {
		t.Fatalf("joined_participants after + = %d, want 1", got)
	}

	// increment again 1 -> 2
	if _, err := ds.IncrementOrDecrementNumParticipants("sid-1", "+"); err != nil {
		t.Fatalf("increment from 1 failed: %v", err)
	}
	if got := readJoinedParticipants(t, gdb, "sid-1"); got != 2 {
		t.Fatalf("joined_participants after second + = %d, want 2", got)
	}

	// decrement 2 -> 1
	if _, err := ds.IncrementOrDecrementNumParticipants("sid-1", "-"); err != nil {
		t.Fatalf("decrement from 2 failed: %v", err)
	}
	if got := readJoinedParticipants(t, gdb, "sid-1"); got != 1 {
		t.Fatalf("joined_participants after - = %d, want 1", got)
	}

	// decrement 1 -> 0
	if _, err := ds.IncrementOrDecrementNumParticipants("sid-1", "-"); err != nil {
		t.Fatalf("decrement from 1 failed: %v", err)
	}
	if got := readJoinedParticipants(t, gdb, "sid-1"); got != 0 {
		t.Fatalf("joined_participants after second - = %d, want 0", got)
	}

	// decrement at 0 stays clamped at 0
	if _, err := ds.IncrementOrDecrementNumParticipants("sid-1", "-"); err != nil {
		t.Fatalf("decrement at 0 failed: %v", err)
	}
	if got := readJoinedParticipants(t, gdb, "sid-1"); got != 0 {
		t.Fatalf("joined_participants after clamp = %d, want 0", got)
	}

	// invalid operator is rejected and leaves the value untouched
	if err := gdb.Model(&dbmodels.RoomInfo{}).Where("sid = ?", "sid-1").Update("joined_participants", 5).Error; err != nil {
		t.Fatalf("failed to seed participants: %v", err)
	}
	for _, op := range []string{"", "*", "x", "++", " +"} {
		if _, err := ds.IncrementOrDecrementNumParticipants("sid-1", op); err == nil {
			t.Fatalf("expected error for invalid operator %q", op)
		}
	}
	if got := readJoinedParticipants(t, gdb, "sid-1"); got != 5 {
		t.Fatalf("joined_participants after invalid operators = %d, want 5", got)
	}

	// unknown sid affects no rows and returns no error
	if rows, err := ds.IncrementOrDecrementNumParticipants("missing-sid", "+"); err != nil || rows != 0 {
		t.Fatalf("increment for unknown sid = (rows=%d, err=%v), want (0, nil)", rows, err)
	}
}
