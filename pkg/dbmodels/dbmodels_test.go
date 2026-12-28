package dbmodels

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mynaparrot/plugnmeet-protocol/plugnmeet"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// openSQLiteTestDB opens a private, file-backed SQLite database with foreign
// key enforcement enabled, mirroring the DSN defaults of the server's SQLite
// connection settings.
func openSQLiteTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	dsn := "file:" + filepath.Join(t.TempDir(), "dbmodels_test.db") + "?_foreign_keys=on"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get sql.DB: %v", err)
	}
	// SQLite allows a single writer; one connection also keeps PRAGMAs and
	// in-memory state predictable across queries.
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})

	return db
}

func migrateAllModels(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&RoomInfo{}, &Recording{}, &RoomArtifact{}, &Analytics{}); err != nil {
		t.Fatalf("AutoMigrate failed: %v", err)
	}
}

func TestAutoMigrateTwiceOnSQLite(t *testing.T) {
	db := openSQLiteTestDB(t)

	migrateAllModels(t, db)
	// a second run must be a no-op without errors or duplicate objects
	migrateAllModels(t, db)

	for _, model := range []any{&RoomInfo{}, &Recording{}, &RoomArtifact{}, &Analytics{}} {
		if !db.Migrator().HasTable(model) {
			table := tableNameOf(model)
			t.Errorf("table %q was not created", table)
		}
	}
}

func tableNameOf(model any) string {
	switch model.(type) {
	case *RoomInfo:
		return new(RoomInfo).TableName()
	case *Recording:
		return new(Recording).TableName()
	case *RoomArtifact:
		return new(RoomArtifact).TableName()
	case *Analytics:
		return new(Analytics).TableName()
	}
	return ""
}

func TestUniqueIndexNamesOnSQLite(t *testing.T) {
	db := openSQLiteTestDB(t)
	migrateAllModels(t, db)

	type indexRow struct {
		Name    string
		TblName string
	}
	var rows []indexRow
	err := db.Raw(
		"SELECT name, tbl_name FROM sqlite_master WHERE type = 'index' AND name NOT LIKE 'sqlite_autoindex%' ORDER BY name",
	).Scan(&rows).Error
	if err != nil {
		t.Fatalf("failed to read sqlite_master indexes: %v", err)
	}

	seen := make(map[string]string, len(rows))
	for _, row := range rows {
		if prev, dup := seen[row.Name]; dup {
			t.Fatalf("index name %q is used by both %q and %q", row.Name, prev, row.TblName)
		}
		seen[row.Name] = row.TblName
	}

	required := []indexRow{
		{Name: "idx_room_info_room_id", TblName: new(RoomInfo).TableName()},
		{Name: "idx_recordings_room_id", TblName: new(Recording).TableName()},
		{Name: "idx_artifacts_room_id", TblName: new(RoomArtifact).TableName()},
		{Name: "idx_artifacts_type", TblName: new(RoomArtifact).TableName()},
		{Name: "idx_analytics_room_id", TblName: new(Analytics).TableName()},
	}
	for _, want := range required {
		got, ok := seen[want.Name]
		if !ok {
			t.Errorf("required index %q was not created", want.Name)
			continue
		}
		if got != want.TblName {
			t.Errorf("index %q belongs to table %q, want %q", want.Name, got, want.TblName)
		}
	}

	// the composite room_info index must still cover roomId + is_running
	var compositeCols []struct {
		Name string
	}
	err = db.Raw("PRAGMA index_info('idx_room_info_room_id')").Scan(&compositeCols).Error
	if err != nil {
		t.Fatalf("failed to inspect idx_room_info_room_id: %v", err)
	}
	var cols []string
	for _, c := range compositeCols {
		cols = append(cols, c.Name)
	}
	if strings.Join(cols, ",") != "roomId,is_running" {
		t.Errorf("idx_room_info_room_id columns = %v, want [roomId is_running]", cols)
	}
}

func TestCRUDOnSQLite(t *testing.T) {
	db := openSQLiteTestDB(t)
	migrateAllModels(t, db)

	room := &RoomInfo{
		RoomTitle:          "test room",
		RoomId:             "room-1",
		Sid:                "sid-1",
		JoinedParticipants: 3,
		IsRunning:          1,
		CreationTime:       1700000000,
	}
	if err := db.Create(room).Error; err != nil {
		t.Fatalf("failed to create room: %v", err)
	}
	if room.ID == 0 {
		t.Fatal("expected room primary key to be assigned")
	}

	// defaults must be applied by the database
	var storedRoom RoomInfo
	if err := db.Where("sid = ?", "sid-1").Take(&storedRoom).Error; err != nil {
		t.Fatalf("failed to read room: %v", err)
	}
	if storedRoom.RoomTitle != "test room" || storedRoom.JoinedParticipants != 3 || storedRoom.IsRunning != 1 {
		t.Fatalf("stored room = %+v, want the created values", storedRoom)
	}
	if storedRoom.Created.IsZero() || storedRoom.Modified.IsZero() {
		t.Fatalf("expected non-zero timestamps, got created=%v modified=%v", storedRoom.Created, storedRoom.Modified)
	}

	defaultRoom := &RoomInfo{RoomId: "room-defaults", Sid: "sid-defaults"}
	if err := db.Create(defaultRoom).Error; err != nil {
		t.Fatalf("failed to create room with defaults: %v", err)
	}
	var storedDefault RoomInfo
	if err := db.Where("sid = ?", "sid-defaults").Take(&storedDefault).Error; err != nil {
		t.Fatalf("failed to read default room: %v", err)
	}
	if storedDefault.JoinedParticipants != 0 || storedDefault.IsRunning != 0 || storedDefault.IsRecording != 0 {
		t.Fatalf("expected zero defaults, got %+v", storedDefault)
	}

	recording := &Recording{
		RecordID:     "rec-1",
		RoomID:       "room-1",
		RoomSid:      sql.NullString{String: "sid-1", Valid: true},
		RecorderID:   "recorder-1",
		FilePath:     "/tmp/rec-1.mp4",
		Size:         "123.45",
		Published:    1,
		Metadata:     `{"key":"value"}`,
		CreationTime: 1700000001,
	}
	if err := db.Create(recording).Error; err != nil {
		t.Fatalf("failed to create recording: %v", err)
	}

	artifact := &RoomArtifact{
		ArtifactId:  "artifact-1",
		RoomTableID: room.ID,
		RoomId:      "room-1",
		Type:        RoomArtifactType(plugnmeet.RoomArtifactType_MEETING_ANALYTICS),
		Metadata:    `{"key":"value"}`,
	}
	if err := db.Create(artifact).Error; err != nil {
		t.Fatalf("failed to create artifact: %v", err)
	}

	analytics := &Analytics{
		RoomTableID:      room.ID,
		RoomID:           "room-1",
		FileID:           "file-1",
		FileName:         "analytics.json",
		FileSize:         12.5,
		RoomCreationTime: 1700000000,
		CreationTime:     1700000002,
	}
	if err := db.Create(analytics).Error; err != nil {
		t.Fatalf("failed to create analytics: %v", err)
	}

	// read
	var storedRecording Recording
	if err := db.Where("record_id = ?", "rec-1").Take(&storedRecording).Error; err != nil {
		t.Fatalf("failed to read recording: %v", err)
	}
	if storedRecording.RoomID != "room-1" || !storedRecording.RoomSid.Valid || storedRecording.RoomSid.String != "sid-1" || storedRecording.Published != 1 {
		t.Fatalf("stored recording = %+v, want created values", storedRecording)
	}

	var storedArtifact RoomArtifact
	if err := db.Where("artifact_id = ?", "artifact-1").Take(&storedArtifact).Error; err != nil {
		t.Fatalf("failed to read artifact: %v", err)
	}
	if storedArtifact.Type != RoomArtifactType(plugnmeet.RoomArtifactType_MEETING_ANALYTICS) {
		t.Fatalf("stored artifact type = %v, want MEETING_ANALYTICS", storedArtifact.Type)
	}

	var storedAnalytics Analytics
	if err := db.Where("file_id = ?", "file-1").Take(&storedAnalytics).Error; err != nil {
		t.Fatalf("failed to read analytics: %v", err)
	}
	if storedAnalytics.RoomTableID != room.ID || storedAnalytics.FileSize != 12.5 {
		t.Fatalf("stored analytics = %+v, want created values", storedAnalytics)
	}

	// update
	if err := db.Model(&RoomInfo{}).Where("id = ?", room.ID).Update("room_title", "updated room").Error; err != nil {
		t.Fatalf("failed to update room: %v", err)
	}
	var updatedRoom RoomInfo
	if err := db.Where("id = ?", room.ID).Take(&updatedRoom).Error; err != nil {
		t.Fatalf("failed to re-read room: %v", err)
	}
	if updatedRoom.RoomTitle != "updated room" {
		t.Fatalf("updated room title = %q, want updated room", updatedRoom.RoomTitle)
	}

	// delete
	if err := db.Where("record_id = ?", "rec-1").Delete(&Recording{}).Error; err != nil {
		t.Fatalf("failed to delete recording: %v", err)
	}
	var count int64
	if err := db.Model(&Recording{}).Where("record_id = ?", "rec-1").Count(&count).Error; err != nil {
		t.Fatalf("failed to count recordings: %v", err)
	}
	if count != 0 {
		t.Fatalf("recording count after delete = %d, want 0", count)
	}
}

func TestForeignKeysOnSQLite(t *testing.T) {
	db := openSQLiteTestDB(t)
	migrateAllModels(t, db)

	// a child row pointing at a missing room must be rejected
	orphanRecording := &Recording{
		RecordID:   "rec-orphan",
		RoomID:     "missing-room",
		RoomSid:    sql.NullString{String: "missing-sid", Valid: true},
		RecorderID: "recorder-1",
		FilePath:   "/tmp/orphan.mp4",
		Size:       "1",
		Published:  1,
	}
	if err := db.Create(orphanRecording).Error; err == nil {
		t.Fatal("expected foreign key violation for recording with unknown room_sid")
	}

	orphanArtifact := &RoomArtifact{
		ArtifactId:  "artifact-orphan",
		RoomTableID: 999999,
		RoomId:      "missing-room",
		Type:        RoomArtifactType(plugnmeet.RoomArtifactType_MEETING_ANALYTICS),
	}
	if err := db.Create(orphanArtifact).Error; err == nil {
		t.Fatal("expected foreign key violation for artifact with unknown room_table_id")
	}

	// with a real parent the child row is accepted, and the parent cannot be
	// deleted while referenced (ON DELETE RESTRICT)
	room := &RoomInfo{RoomId: "room-fk", Sid: "sid-fk"}
	if err := db.Create(room).Error; err != nil {
		t.Fatalf("failed to create parent room: %v", err)
	}
	recording := &Recording{
		RecordID:   "rec-valid",
		RoomID:     room.RoomId,
		RoomSid:    sql.NullString{String: room.Sid, Valid: true},
		RecorderID: "recorder-1",
		FilePath:   "/tmp/valid.mp4",
		Size:       "1",
		Published:  1,
	}
	if err := db.Create(recording).Error; err != nil {
		t.Fatalf("failed to create recording for existing room: %v", err)
	}
	if err := db.Delete(room).Error; err == nil {
		t.Fatal("expected RESTRICT error when deleting a referenced room")
	}
}
