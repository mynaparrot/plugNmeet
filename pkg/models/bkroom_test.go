package models

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	insightsstore "github.com/mynaparrot/plugnmeet-insights/store"

	"github.com/mynaparrot/plugnmeet-insights"
	insightsservice "github.com/mynaparrot/plugnmeet-insights/service"
	"github.com/mynaparrot/plugnmeet-protocol/connections"
	"github.com/mynaparrot/plugnmeet-protocol/plugnmeet"
	"github.com/mynaparrot/plugnmeet-server/pkg/config"
	"github.com/mynaparrot/plugnmeet-server/pkg/dbmodels"
	"github.com/mynaparrot/plugnmeet-server/pkg/helpers"
	dbservice "github.com/mynaparrot/plugnmeet-server/pkg/services/db"
	natsservice "github.com/mynaparrot/plugnmeet-server/pkg/services/nats"
	redisservice "github.com/mynaparrot/plugnmeet-server/pkg/services/redis"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/redis/go-redis/v9"
	"github.com/sirupsen/logrus"
	"google.golang.org/protobuf/encoding/protojson"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestBreakoutParentRoomRefFormatAndParse(t *testing.T) {
	tests := []struct {
		name      string
		ref       string
		wantRoom  string
		wantTable uint64
		wantErr   bool
	}{
		{name: "valid", ref: helpers.FormatBreakoutParentRoomRef("room-1", 42), wantRoom: "room-1", wantTable: 42},
		{name: "valid room id with colon", ref: "room:1:7", wantRoom: "room:1", wantTable: 7},
		{name: "empty", ref: "", wantErr: true},
		{name: "no separator", ref: "room-1", wantErr: true},
		{name: "empty room id", ref: ":42", wantErr: true},
		{name: "empty table id", ref: "room-1:", wantErr: true},
		{name: "non numeric table id", ref: "room-1:abc", wantErr: true},
		{name: "zero table id", ref: "room-1:0", wantErr: true},
		{name: "negative table id", ref: "room-1:-1", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			roomId, tableId, err := helpers.ParseBreakoutParentRoomRef(tt.ref)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got roomId=%q tableId=%d", tt.ref, roomId, tableId)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tt.ref, err)
			}
			if roomId != tt.wantRoom || tableId != tt.wantTable {
				t.Fatalf("got (%q, %d), want (%q, %d)", roomId, tableId, tt.wantRoom, tt.wantTable)
			}
		})
	}
}

func TestPlainParentRoomIdFromRef(t *testing.T) {
	if got := helpers.PlainParentRoomIdFromRef(helpers.FormatBreakoutParentRoomRef("parent-room", 9)); got != "parent-room" {
		t.Fatalf("got %q, want parent-room", got)
	}
	if got := helpers.PlainParentRoomIdFromRef(""); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
	if got := helpers.PlainParentRoomIdFromRef("parent-room"); got != "" {
		t.Fatalf("got %q, want empty for malformed reference", got)
	}
}

// TestPrepareRoomDbInfoCopiesParentReference locks in that DB preparation only
// copies the parent reference carried by the room metadata (which breakout
// room creation fills with `<plain roomId>:<parent table id>`); it must not do
// its own NATS lookup or formatting.
func TestPrepareRoomDbInfoCopiesParentReference(t *testing.T) {
	ref := helpers.FormatBreakoutParentRoomRef("parent-room", 7)
	child := &plugnmeet.CreateRoomReq{
		RoomId: "parent-room-1",
		Metadata: &plugnmeet.RoomMetadata{
			RoomTitle:      "child",
			IsBreakoutRoom: true,
			ParentRoomId:   ref,
		},
	}

	m := &RoomModel{}
	info, sid := m.prepareRoomDbInfo(child, nil)
	if sid == "" {
		t.Fatal("expected a generated room sid")
	}
	if info.RoomId != child.RoomId || info.IsBreakoutRoom != 1 || info.ParentRoomID != ref {
		t.Fatalf("child row = (roomId=%q, breakout=%d, parent=%q), want (%q, 1, %q)",
			info.RoomId, info.IsBreakoutRoom, info.ParentRoomID, child.RoomId, ref)
	}

	parentRoomId, parentTableId, err := helpers.ParseBreakoutParentRoomRef(info.ParentRoomID)
	if err != nil {
		t.Fatalf("stored parent reference %q is not parseable: %v", info.ParentRoomID, err)
	}
	if parentRoomId != "parent-room" || parentTableId != 7 {
		t.Fatalf("stored parent reference resolves to (%q, %d), want (parent-room, 7)", parentRoomId, parentTableId)
	}

	// updating an existing row must overwrite the reference with the metadata value
	existing := &dbmodels.RoomInfo{RoomId: child.RoomId}
	updated, _ := m.prepareRoomDbInfo(child, existing)
	if updated != existing || updated.ParentRoomID != ref {
		t.Fatalf("existing row parent reference = %q, want %q", updated.ParentRoomID, ref)
	}

	// main rooms carry no parent reference
	main := &plugnmeet.CreateRoomReq{
		RoomId:   "main-room",
		Metadata: &plugnmeet.RoomMetadata{RoomTitle: "main"},
	}
	mainInfo, _ := m.prepareRoomDbInfo(main, nil)
	if mainInfo.IsBreakoutRoom != 0 || mainInfo.ParentRoomID != "" {
		t.Fatalf("main room row = (breakout=%d, parent=%q), want (0, \"\")",
			mainInfo.IsBreakoutRoom, mainInfo.ParentRoomID)
	}
}

// TestIsBreakoutChildOfParent locks in the parent-session check that guards
// joining, ending and reusing a breakout room: a room counts as a child of a
// parent session only when both the breakout flag and the exact parent
// reference carried by that session match.
func TestIsBreakoutChildOfParent(t *testing.T) {
	ref := helpers.FormatBreakoutParentRoomRef("parent-room", 42)

	tests := []struct {
		name      string
		meta      *plugnmeet.RoomMetadata
		parentRef string
		want      bool
	}{
		{name: "matching breakout child", meta: &plugnmeet.RoomMetadata{IsBreakoutRoom: true, ParentRoomId: ref}, parentRef: ref, want: true},
		{name: "non-breakout room", meta: &plugnmeet.RoomMetadata{ParentRoomId: ref}, parentRef: ref},
		{name: "other parent session", meta: &plugnmeet.RoomMetadata{IsBreakoutRoom: true, ParentRoomId: helpers.FormatBreakoutParentRoomRef("parent-room", 43)}, parentRef: ref},
		{name: "other parent room", meta: &plugnmeet.RoomMetadata{IsBreakoutRoom: true, ParentRoomId: helpers.FormatBreakoutParentRoomRef("other-room", 42)}, parentRef: ref},
		{name: "empty metadata", meta: nil, parentRef: ref},
		{name: "empty requested reference", meta: &plugnmeet.RoomMetadata{IsBreakoutRoom: true, ParentRoomId: ref}, parentRef: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isBreakoutChildOfParent(tt.meta, tt.parentRef); got != tt.want {
				t.Fatalf("isBreakoutChildOfParent() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestUsageArtifactProvenance(t *testing.T) {
	m := &ArtifactModel{}

	mainRoom := &plugnmeet.RoomArtifactMetadata{}
	m.setUsageArtifactProvenance(mainRoom, 11, false)
	if mainRoom.OccurredInBreakoutRoom == nil || *mainRoom.OccurredInBreakoutRoom || mainRoom.SourceRoomTableId != 11 {
		t.Fatalf("main provenance = (breakout=%v, table=%d), want (false, 11)", mainRoom.OccurredInBreakoutRoom, mainRoom.SourceRoomTableId)
	}
	assertMarshaledProvenance(t, mainRoom, `"occurredInBreakoutRoom":false`)

	breakoutRoom := &plugnmeet.RoomArtifactMetadata{}
	m.setUsageArtifactProvenance(breakoutRoom, 23, true)
	if breakoutRoom.OccurredInBreakoutRoom == nil || !*breakoutRoom.OccurredInBreakoutRoom || breakoutRoom.SourceRoomTableId != 23 {
		t.Fatalf("breakout provenance = (breakout=%v, table=%d), want (true, 23)", breakoutRoom.OccurredInBreakoutRoom, breakoutRoom.SourceRoomTableId)
	}
	assertMarshaledProvenance(t, breakoutRoom, `"occurredInBreakoutRoom":true`)
}

// assertMarshaledProvenance verifies that the provenance field is present in the
// protojson representation stored in the DB, for both true and false values.
// protojson emits the default JSON (camelCase) field name here, matching the
// rest of the stored metadata.
func assertMarshaledProvenance(t *testing.T, metadata *plugnmeet.RoomArtifactMetadata, want string) {
	t.Helper()

	marshal, err := protojson.Marshal(metadata)
	if err != nil {
		t.Fatalf("failed to marshal metadata: %v", err)
	}
	if !strings.Contains(string(marshal), want) {
		t.Fatalf("marshaled metadata %s does not contain %s", marshal, want)
	}
}

func TestUsageArtifactOwnershipUsesExactParentRow(t *testing.T) {
	m, gdb, rc := newArtifactTestEnv(t)

	// Same roomId, two sessions: only the row encoded in the child reference
	// may own the usage artifact.
	oldParent := createTestRoomRow(t, gdb, "parent-room", false, "")
	currentParent := createTestRoomRow(t, gdb, "parent-room", false, "")
	child := createTestRoomRow(t, gdb, "parent-room-1", true, helpers.FormatBreakoutParentRoomRef("parent-room", currentParent.ID))
	seedChatTranslationUsage(t, rc, child.RoomId)
	artifactType := plugnmeet.RoomArtifactType_CHAT_TRANSLATION_USAGE

	m.CreateAllRoomUsageArtifacts(child.RoomId, child.Sid, child.ID, m.log)

	artifacts, total, err := m.ds.GetArtifacts([]string{"parent-room"}, nil, &artifactType, 0, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(artifacts) != 1 {
		t.Fatalf("got %d artifacts, want exactly 1", total)
	}

	artifact := artifacts[0]
	if artifact.RoomId != currentParent.RoomId {
		t.Fatalf("artifact owner roomId = %q, want %q", artifact.RoomId, currentParent.RoomId)
	}
	if artifact.RoomTableID != currentParent.ID {
		t.Fatalf("artifact owner table id = %d, want %d (not %d)", artifact.RoomTableID, currentParent.ID, oldParent.ID)
	}

	metadata := decodeArtifactMetadata(t, artifact.Metadata)
	if metadata.OccurredInBreakoutRoom == nil || !*metadata.OccurredInBreakoutRoom {
		t.Fatal("expected occurredInBreakoutRoom=true")
	}
	if !strings.Contains(artifact.Metadata, `"occurredInBreakoutRoom":true`) {
		t.Fatalf("marshaled metadata %s does not contain occurredInBreakoutRoom:true", artifact.Metadata)
	}
	if metadata.SourceRoomTableId != child.ID {
		t.Fatalf("source_room_table_id = %d, want %d", metadata.SourceRoomTableId, child.ID)
	}
}

func TestUsageArtifactOwnershipMainRoom(t *testing.T) {
	m, gdb, rc := newArtifactTestEnv(t)

	mainRoom := createTestRoomRow(t, gdb, "main-room", false, "")
	seedChatTranslationUsage(t, rc, mainRoom.RoomId)
	artifactType := plugnmeet.RoomArtifactType_CHAT_TRANSLATION_USAGE

	m.CreateAllRoomUsageArtifacts(mainRoom.RoomId, mainRoom.Sid, mainRoom.ID, m.log)

	artifacts, total, err := m.ds.GetArtifacts([]string{mainRoom.RoomId}, nil, &artifactType, 0, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(artifacts) != 1 {
		t.Fatalf("got %d artifacts, want exactly 1", total)
	}

	artifact := artifacts[0]
	if artifact.RoomId != mainRoom.RoomId || artifact.RoomTableID != mainRoom.ID {
		t.Fatalf("owner = (%q, %d), want (%q, %d)", artifact.RoomId, artifact.RoomTableID, mainRoom.RoomId, mainRoom.ID)
	}

	metadata := decodeArtifactMetadata(t, artifact.Metadata)
	if metadata.OccurredInBreakoutRoom == nil {
		t.Fatal("expected occurredInBreakoutRoom to be present for main-room usage")
	}
	if *metadata.OccurredInBreakoutRoom {
		t.Fatal("expected occurredInBreakoutRoom=false")
	}
	if !strings.Contains(artifact.Metadata, `"occurredInBreakoutRoom":false`) {
		t.Fatalf("marshaled metadata %s does not contain occurredInBreakoutRoom:false", artifact.Metadata)
	}
	if metadata.SourceRoomTableId != mainRoom.ID {
		t.Fatalf("source_room_table_id = %d, want %d", metadata.SourceRoomTableId, mainRoom.ID)
	}
}

func TestUsageArtifactOwnerResolutionFailureKeepsCostData(t *testing.T) {
	m, gdb, rc := newArtifactTestEnv(t)

	child := createTestRoomRow(t, gdb, "orphan-breakout", true, "parent-without-table-id")
	key := seedChatTranslationUsage(t, rc, child.RoomId)
	artifactType := plugnmeet.RoomArtifactType_CHAT_TRANSLATION_USAGE

	m.CreateAllRoomUsageArtifacts(child.RoomId, child.Sid, child.ID, m.log)

	artifacts, total, err := m.ds.GetArtifacts(nil, nil, &artifactType, 0, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 || len(artifacts) != 0 {
		t.Fatalf("got %d artifacts, want none when parent resolution fails", total)
	}

	usage, err := rc.HGet(context.Background(), key, redisservice.TotalUsageField).Result()
	if err != nil {
		t.Fatalf("expected source cost data to be preserved, got error: %v", err)
	}
	if usage == "" {
		t.Fatal("expected source cost data to be preserved, but it was consumed")
	}
}

// installDumpTablePrefix is the table prefix used by sql_dump/install.sql. The
// project tables themselves are created through config.FormatDBTable, which is a
// no-op when no prefix is configured (as in tests).
const installDumpTablePrefix = "pnm_"

// createTestSchemaFromInstallDump recreates the requested tables from
// root/sql_dump/install.sql, so tests exercise the real project schema
// instead of a hand-maintained copy. The dbmodels tags are portable, but the
// MySQL dump column definitions are still reused as-is (with the MySQL-only
// bits rewritten for SQLite) because install.sql is the canonical schema.
func createTestSchemaFromInstallDump(t *testing.T, gdb *gorm.DB, tables ...string) {
	t.Helper()

	dump, err := os.ReadFile(filepath.Join("..", "..", "sql_dump", "install.sql"))
	if err != nil {
		t.Fatalf("failed to read install.sql schema: %v", err)
	}
	for _, table := range tables {
		ddl := sqliteDDLFromInstallDump(string(dump), table)
		if ddl == "" {
			t.Fatalf("table %q not found in install.sql", installDumpTablePrefix+table)
		}
		if err := gdb.Exec(ddl).Error; err != nil {
			t.Fatalf("failed to create %s test table from install.sql: %v", table, err)
		}
	}
}

// sqliteDDLFromInstallDump builds a SQLite CREATE TABLE statement for one of
// the two tables used here from the backtick column lines of its install.sql
// block. Indexes, unique keys, foreign keys and ENGINE clauses are skipped;
// only the MySQL bits used by the current dump are rewritten (the
// auto-increment id, current_timestamp() defaults, the inline ON UPDATE
// clause and UNSIGNED, if present). Returns "" when the table is not in the dump.
func sqliteDDLFromInstallDump(dump, table string) string {
	start := strings.Index(dump, "CREATE TABLE IF NOT EXISTS `"+installDumpTablePrefix+table+"`")
	if start < 0 {
		return ""
	}
	block := dump[start:]
	if end := strings.Index(block, ";"); end >= 0 {
		block = block[:end]
	}

	var columns []string
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSuffix(strings.TrimSpace(line), ",")
		if !strings.HasPrefix(line, "`") {
			continue
		}
		if strings.Contains(line, "AUTO_INCREMENT") {
			columns = append(columns, "`id` INTEGER PRIMARY KEY AUTOINCREMENT")
			continue
		}
		line = strings.ReplaceAll(line, "ON UPDATE current_timestamp()", "")
		line = strings.ReplaceAll(line, "current_timestamp()", "CURRENT_TIMESTAMP")
		line = strings.ReplaceAll(line, " UNSIGNED", "")
		columns = append(columns, strings.TrimRight(line, " \t"))
	}

	return fmt.Sprintf("CREATE TABLE %s (\n\t%s\n)", config.FormatDBTable(table), strings.Join(columns, ",\n\t"))
}

func newArtifactTestEnv(t *testing.T) (*ArtifactModel, *gorm.DB, redis.UniversalClient) {
	t.Helper()

	ctx := context.Background()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	gdb, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatalf("failed to open sqlite test db: %v", err)
	}
	createTestSchemaFromInstallDump(t, gdb, "room_info", "room_artifacts")

	logger := logrus.New()
	logger.SetLevel(logrus.PanicLevel)
	ds := dbservice.New(dbservice.Args{Ctx: ctx, Db: gdb, Logger: logger})

	host := os.Getenv("TEST_REDIS_HOST")
	if host == "" {
		host = "localhost:6379"
	}
	rc := redis.NewClient(&redis.Options{Addr: host})
	if err := rc.Ping(ctx).Err(); err != nil {
		t.Skipf("no redis fixture at %s: %v", host, err)
	}
	t.Cleanup(func() {
		_ = rc.Close()
	})

	ttl := 2 * time.Minute
	storagePath := t.TempDir()
	app := &config.AppConfig{
		RedisInfo:         connections.RedisInfo{DefaultTTL: &ttl},
		Insights:          &insights.InsightsConfig{},
		ArtifactsSettings: &config.ArtifactsSettings{StoragePath: &storagePath},
	}
	rs := redisservice.New(redisservice.Args{Ctx: ctx, Rc: rc, App: app, Logger: logger})
	analyticsModel := &AnalyticsModel{app: app}

	m := &ArtifactModel{
		ctx:            ctx,
		app:            app,
		ds:             ds,
		rs:             rs,
		analyticsModel: analyticsModel,
		log:            logger.WithField("test", "artifact"),
	}
	return m, gdb, rc
}

func createTestRoomRow(t *testing.T, gdb *gorm.DB, roomId string, isBreakout bool, parentRef string) *dbmodels.RoomInfo {
	t.Helper()

	breakout := 0
	if isBreakout {
		breakout = 1
	}
	row := &dbmodels.RoomInfo{
		RoomId:         roomId,
		Sid:            fmt.Sprintf("%s-%d", roomId, time.Now().UnixNano()),
		IsRunning:      0,
		IsBreakoutRoom: breakout,
		ParentRoomID:   parentRef,
	}
	if err := gdb.Create(row).Error; err != nil {
		t.Fatalf("failed to create room row: %v", err)
	}
	return row
}

func seedChatTranslationUsage(t *testing.T, rc redis.UniversalClient, roomId string) string {
	t.Helper()

	key := fmt.Sprintf("%s:%s:usage", insightsstore.ChatTranslationRedisKey, roomId)
	if err := rc.HSet(context.Background(), key, map[string]interface{}{
		redisservice.TotalUsageField: int64(120),
		"user-1":                     int64(120),
	}).Err(); err != nil {
		t.Fatalf("failed to seed chat translation usage: %v", err)
	}
	t.Cleanup(func() {
		_ = rc.Del(context.Background(), key).Err()
	})
	return key
}

func decodeArtifactMetadata(t *testing.T, raw string) *plugnmeet.RoomArtifactMetadata {
	t.Helper()

	metadata := new(plugnmeet.RoomArtifactMetadata)
	if err := protojson.Unmarshal([]byte(raw), metadata); err != nil {
		t.Fatalf("failed to decode artifact metadata: %v", err)
	}
	return metadata
}

// TestAIAgentSessionSummaryArtifactBreakoutOwnedByParent locks in that a
// breakout AI session writes both its summary file artifact and its usage
// artifact under the parent room, while keeping the breakout provenance and
// the learner's user info.
func TestAIAgentSessionSummaryArtifactBreakoutOwnedByParent(t *testing.T) {
	m, gdb, _ := newArtifactTestEnv(t)

	parent := createTestRoomRow(t, gdb, "parent-room", false, "")
	child := createTestRoomRow(t, gdb, "parent-room-bk", true, helpers.FormatBreakoutParentRoomRef(parent.RoomId, parent.ID))

	summary := &plugnmeet.AIAgentSessionSummary{
		SummarySource: insightsservice.AIAgentSummarySourceLocalFallback,
		UserInfo: &plugnmeet.RoomArtifactUserInfo{
			UserId:   "learner-1",
			Name:     optionalString("Learner One"),
			ExUserId: optionalString("external-1"),
		},
		Session: &plugnmeet.AIAgentSummarySession{
			RoomId:  child.RoomId,
			RoomSid: child.Sid,
		},
	}

	summaryArtifact, err := m.CreateAIAgentSessionSummaryArtifact(child.ID, child.RoomId, child.Sid, summary, nil, 0, 0, "", m.log)
	if err != nil {
		t.Fatalf("create ai agent session summary artifact: %v", err)
	}
	if summaryArtifact == nil {
		t.Fatal("expected a summary artifact")
	}

	summaryType := plugnmeet.RoomArtifactType_AI_AGENT_SESSION_SUMMARY
	summaries, total, err := m.ds.GetArtifacts([]string{parent.RoomId}, nil, &summaryType, 0, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(summaries) != 1 {
		t.Fatalf("got %d summary artifacts under the parent room, want exactly 1", total)
	}
	summaryRow := summaries[0]
	if summaryRow.RoomId != parent.RoomId || summaryRow.RoomTableID != parent.ID {
		t.Fatalf("summary owner = (%q, %d), want (%q, %d)", summaryRow.RoomId, summaryRow.RoomTableID, parent.RoomId, parent.ID)
	}

	summaryMetadata := decodeArtifactMetadata(t, summaryRow.Metadata)
	if summaryMetadata.OccurredInBreakoutRoom == nil || !*summaryMetadata.OccurredInBreakoutRoom {
		t.Fatal("expected summary occurredInBreakoutRoom=true")
	}
	if summaryMetadata.SourceRoomTableId != child.ID {
		t.Fatalf("summary source_room_table_id = %d, want %d", summaryMetadata.SourceRoomTableId, child.ID)
	}
	if summaryMetadata.UserInfo == nil || summaryMetadata.UserInfo.GetUserId() != "learner-1" || summaryMetadata.UserInfo.GetName() != "Learner One" {
		t.Fatalf("summary user info = %+v, want learner-1 / Learner One", summaryMetadata.UserInfo)
	}

	expectedSummaryDir := filepath.Join(strings.ToLower(summaryType.String()), parent.RoomId)
	if summaryMetadata.FileInfo == nil || !strings.Contains(summaryMetadata.FileInfo.GetFilePath(), expectedSummaryDir) {
		t.Fatalf("summary file path = %q, want it under %q", summaryMetadata.GetFileInfo().GetFilePath(), expectedSummaryDir)
	}
	absolutePath := filepath.Join(*m.app.ArtifactsSettings.StoragePath, summaryMetadata.FileInfo.GetFilePath())
	if _, err = os.Stat(absolutePath); err != nil {
		t.Fatalf("summary file %q does not exist: %v", absolutePath, err)
	}

	usageType := plugnmeet.RoomArtifactType_AI_AGENT_USAGE
	usages, total, err := m.ds.GetArtifacts([]string{parent.RoomId}, nil, &usageType, 0, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(usages) != 1 {
		t.Fatalf("got %d usage artifacts under the parent room, want exactly 1", total)
	}
	usageRow := usages[0]
	if usageRow.RoomId != parent.RoomId || usageRow.RoomTableID != parent.ID {
		t.Fatalf("usage owner = (%q, %d), want (%q, %d)", usageRow.RoomId, usageRow.RoomTableID, parent.RoomId, parent.ID)
	}

	usageMetadata := decodeArtifactMetadata(t, usageRow.Metadata)
	if usageMetadata.OccurredInBreakoutRoom == nil || !*usageMetadata.OccurredInBreakoutRoom {
		t.Fatal("expected usage occurredInBreakoutRoom=true")
	}
	if usageMetadata.SourceRoomTableId != child.ID {
		t.Fatalf("usage source_room_table_id = %d, want %d", usageMetadata.SourceRoomTableId, child.ID)
	}
	if usageMetadata.UserInfo == nil || usageMetadata.UserInfo.GetUserId() != "learner-1" || usageMetadata.UserInfo.GetName() != "Learner One" {
		t.Fatalf("usage user info = %+v, want learner-1 / Learner One", usageMetadata.UserInfo)
	}
	if usageMetadata.GetReferenceArtifactId() != summaryArtifact.ArtifactId {
		t.Fatalf("usage reference artifact = %q, want %q", usageMetadata.GetReferenceArtifactId(), summaryArtifact.ArtifactId)
	}
}

// bucketJetStream keeps the key-value entries of each room bucket separate, so
// a test can hold the info and metadata of a parent room and its breakout child
// at the same time.
type bucketJetStream struct {
	jetstream.JetStream
	mu       sync.Mutex
	buckets  map[string]map[string][]byte
	revision atomic.Uint64
}

func newBucketJetStream() *bucketJetStream {
	return &bucketJetStream{buckets: map[string]map[string][]byte{}}
}

// seedRoom stores the info keys and metadata of one active room.
func (j *bucketJetStream) seedRoom(t *testing.T, roomId string, tableId uint64, meta *plugnmeet.RoomMetadata) {
	t.Helper()

	raw, err := protojson.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal room metadata: %v", err)
	}

	j.mu.Lock()
	defer j.mu.Unlock()
	j.buckets[natsservice.ConsolidatedRoomBucketPrefix+roomId] = map[string][]byte{
		natsservice.RoomInfoKeyPrefix + natsservice.RoomDbTableIdKey: []byte(strconv.FormatUint(tableId, 10)),
		natsservice.RoomInfoKeyPrefix + natsservice.RoomIdKey:        []byte(roomId),
		natsservice.RoomInfoKeyPrefix + natsservice.RoomSidKey:       []byte("sid-" + roomId),
		natsservice.RoomInfoKeyPrefix + natsservice.RoomStatusKey:    []byte(natsservice.RoomStatusActive),
		natsservice.RoomInfoKeyPrefix + natsservice.RoomMetadataKey:  raw,
	}
}

func (j *bucketJetStream) KeyValue(_ context.Context, bucket string) (jetstream.KeyValue, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if _, ok := j.buckets[bucket]; !ok {
		return nil, jetstream.ErrBucketNotFound
	}
	return bucketKV{js: j, bucket: bucket}, nil
}

func (j *bucketJetStream) CreateOrUpdateKeyValue(_ context.Context, cfg jetstream.KeyValueConfig) (jetstream.KeyValue, error) {
	j.mu.Lock()
	if _, ok := j.buckets[cfg.Bucket]; !ok {
		j.buckets[cfg.Bucket] = map[string][]byte{}
	}
	j.mu.Unlock()
	return bucketKV{js: j, bucket: cfg.Bucket}, nil
}

func (j *bucketJetStream) Publish(context.Context, string, []byte, ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
	return &jetstream.PubAck{}, nil
}

type bucketKV struct {
	jetstream.KeyValue
	js     *bucketJetStream
	bucket string
}

func (kv bucketKV) Get(_ context.Context, key string) (jetstream.KeyValueEntry, error) {
	kv.js.mu.Lock()
	defer kv.js.mu.Unlock()
	value, ok := kv.js.buckets[kv.bucket][key]
	if !ok {
		return nil, jetstream.ErrKeyNotFound
	}
	return memoryEntry{raw: value}, nil
}

func (kv bucketKV) PutString(_ context.Context, key, value string) (uint64, error) {
	kv.js.mu.Lock()
	defer kv.js.mu.Unlock()
	if kv.js.buckets[kv.bucket] == nil {
		kv.js.buckets[kv.bucket] = map[string][]byte{}
	}
	kv.js.buckets[kv.bucket][key] = []byte(value)
	return kv.js.revision.Add(1), nil
}

func (kv bucketKV) WatchAll(ctx context.Context, _ ...jetstream.WatchOpt) (jetstream.KeyWatcher, error) {
	return newOpenKeyWatcher(ctx), nil
}

func newBreakoutTestNats(t *testing.T, js *bucketJetStream) *natsservice.NatsService {
	t.Helper()

	ttl := 2 * time.Hour
	logger := logrus.New()
	logger.SetLevel(logrus.PanicLevel)
	return natsservice.New(natsservice.Args{
		Ctx:    memoryJetStreamContext(t),
		App:    &config.AppConfig{NatsInfo: config.NatsInfo{DefaultTTL: &ttl}},
		Js:     js,
		Logger: logger,
	})
}

func newBreakoutTestModel(t *testing.T, js *bucketJetStream) *BreakoutRoomModel {
	t.Helper()

	ctx := context.Background()
	ttl := 2 * time.Hour
	logger := logrus.New()
	logger.SetLevel(logrus.PanicLevel)
	app := &config.AppConfig{
		RedisInfo: connections.RedisInfo{DefaultTTL: &ttl},
		NatsInfo:  config.NatsInfo{DefaultTTL: &ttl},
	}
	return &BreakoutRoomModel{
		rs:          redisservice.New(redisservice.Args{Ctx: ctx, Rc: newAIAgentTestRedis(t), App: app, Logger: logger}),
		natsService: newBreakoutTestNats(t, js),
		logger:      logger.WithField("model", "breakout_room"),
	}
}

// seedBreakoutRegistry registers breakoutRoomId under parentRoomId, so the
// model finds the room in Redis before it verifies the target.
func seedBreakoutRegistry(t *testing.T, m *BreakoutRoomModel, parentRoomId, breakoutRoomId string) {
	t.Helper()

	raw, err := protojson.Marshal(&plugnmeet.BreakoutRoom{Id: breakoutRoomId, Users: []*plugnmeet.BreakoutRoomUser{{Id: "user-1", Name: "User One"}}})
	if err != nil {
		t.Fatalf("marshal breakout room: %v", err)
	}
	if err = m.rs.InsertOrUpdateBreakoutRoom(parentRoomId, breakoutRoomId, raw); err != nil {
		t.Fatalf("seed breakout room registry: %v", err)
	}
}

// breakoutTargetCase is a target that must never be accepted as a breakout
// room of the parent session under test, shared by the join and end tests.
type breakoutTargetCase struct {
	name           string
	seedParent     bool
	seedTargetMeta bool
	targetMeta     *plugnmeet.RoomMetadata
}

func breakoutTargetCases(expectedRef string) []breakoutTargetCase {
	return []breakoutTargetCase{
		{name: "non-breakout target is refused", seedParent: true, seedTargetMeta: true, targetMeta: &plugnmeet.RoomMetadata{RoomTitle: "independent"}},
		{name: "misparented target is refused", seedParent: true, seedTargetMeta: true, targetMeta: &plugnmeet.RoomMetadata{RoomTitle: "child", IsBreakoutRoom: true, ParentRoomId: helpers.FormatBreakoutParentRoomRef("other-room", 42)}},
		{name: "other session target is refused", seedParent: true, seedTargetMeta: true, targetMeta: &plugnmeet.RoomMetadata{RoomTitle: "child", IsBreakoutRoom: true, ParentRoomId: helpers.FormatBreakoutParentRoomRef("parent-room", 43)}},
		{name: "missing target metadata is refused", seedParent: true},
		{name: "missing parent info is refused", seedTargetMeta: true, targetMeta: &plugnmeet.RoomMetadata{RoomTitle: "child", IsBreakoutRoom: true, ParentRoomId: expectedRef}},
	}
}

func TestJoinBreakoutRoomRejectsMismatchedTarget(t *testing.T) {
	const (
		parentRoomId  = "parent-room"
		breakoutId    = "parent-room-1"
		parentTableId = 42
	)
	parentMeta := &plugnmeet.RoomMetadata{
		RoomTitle:    "parent",
		RoomFeatures: &plugnmeet.RoomCreateFeatures{BreakoutRoomFeatures: &plugnmeet.BreakoutRoomFeatures{IsActive: true}},
	}

	tests := breakoutTargetCases(helpers.FormatBreakoutParentRoomRef(parentRoomId, parentTableId))

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			js := newBucketJetStream()
			if tt.seedParent {
				js.seedRoom(t, parentRoomId, parentTableId, parentMeta)
			}
			if tt.seedTargetMeta {
				js.seedRoom(t, breakoutId, 43, tt.targetMeta)
			}
			m := newBreakoutTestModel(t, js)
			seedBreakoutRegistry(t, m, parentRoomId, breakoutId)

			// um is left nil: reaching the token mint would panic, so a clean
			// rejection also proves that no token was created.
			token, err := m.JoinBreakoutRoom(context.Background(), &plugnmeet.JoinBreakoutRoomReq{
				RoomId:         parentRoomId,
				BreakoutRoomId: breakoutId,
				UserId:         "user-1",
			}, true)
			if err == nil {
				t.Fatalf("JoinBreakoutRoom() error = nil, token = %q, want a rejection", token)
			}
			if token != "" {
				t.Fatalf("JoinBreakoutRoom() token = %q, want no token", token)
			}
		})
	}
}
