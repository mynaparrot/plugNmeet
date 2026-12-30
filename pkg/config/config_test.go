package config

import (
	"testing"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/mynaparrot/plugnmeet-protocol/connections"
	"github.com/mynaparrot/plugnmeet-protocol/utils"
)

func strPtr(s string) *string { return &s }

func TestNormalizeMaxNumBreakoutRooms(t *testing.T) {
	tests := []struct {
		name string
		in   *uint32
		want uint32
	}{
		{name: "unset becomes cap", in: nil, want: utils.BreakoutRoomMaxCap},
		{name: "zero becomes cap", in: new(uint32(0)), want: utils.BreakoutRoomMaxCap},
		{name: "configured below cap is kept", in: new(uint32(6)), want: 6},
		{name: "at cap stays cap", in: new(utils.BreakoutRoomMaxCap), want: utils.BreakoutRoomMaxCap},
		{name: "above cap is clamped", in: new(uint32(utils.BreakoutRoomMaxCap + 8)), want: utils.BreakoutRoomMaxCap},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &utils.RoomDefaultSettings{MaxNumBreakoutRooms: tt.in}
			normalizeMaxNumBreakoutRooms(s)
			if got := *s.MaxNumBreakoutRooms; got != tt.want {
				t.Fatalf("MaxNumBreakoutRooms = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestGetClientHost(t *testing.T) {
	t.Run("falls back to host with docker rewrite", func(t *testing.T) {
		lk := &LivekitInfo{Host: "http://host.docker.internal:7880"}
		if got := lk.GetClientHost(); got != "http://localhost:7880" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("prefers client host", func(t *testing.T) {
		lk := &LivekitInfo{
			Host:       "http://host.docker.internal:7880",
			ClientHost: strPtr("https://livekit.example.com"),
		}
		if got := lk.GetClientHost(); got != "https://livekit.example.com" {
			t.Fatalf("got %q", got)
		}
	})
}

func TestNewInsightsAppConfigLivekitHosts(t *testing.T) {
	t.Run("keeps internal host and maps explicit client host", func(t *testing.T) {
		conf := &AppConfig{
			LivekitInfo: LivekitInfo{
				Host:       "http://10.1.1.2:7880",
				ClientHost: strPtr("https://livekit.example.com"),
			},
			ArtifactsSettings: &ArtifactsSettings{},
		}

		got := NewInsightsAppConfig(conf).LivekitInfo
		if got.Host != "http://10.1.1.2:7880" {
			t.Errorf("Host = %q, want internal host", got.Host)
		}
		if got.ClientHost != "https://livekit.example.com" {
			t.Errorf("ClientHost = %q, want external host", got.ClientHost)
		}
	})

	t.Run("falls back to internal host when client host is unset", func(t *testing.T) {
		conf := &AppConfig{
			LivekitInfo:       LivekitInfo{Host: "http://host.docker.internal:7880"},
			ArtifactsSettings: &ArtifactsSettings{},
		}

		got := NewInsightsAppConfig(conf).LivekitInfo
		if got.Host != "http://host.docker.internal:7880" {
			t.Errorf("Host = %q, want internal host", got.Host)
		}
		if got.ClientHost != "http://localhost:7880" {
			t.Errorf("ClientHost = %q, want client-facing fallback", got.ClientHost)
		}
	})
}

func TestValidateLivekitInfo(t *testing.T) {
	tests := []struct {
		name    string
		input   *string
		want    *string
		wantErr bool
	}{
		{"nil is allowed", nil, nil, false},
		{"empty becomes nil", strPtr("  "), nil, false},
		{"valid https", strPtr("https://livekit.example.com"), strPtr("https://livekit.example.com"), false},
		{"valid wss with path", strPtr("wss://livekit.example.com/rtc"), strPtr("wss://livekit.example.com/rtc"), false},
		{"trims surrounding spaces", strPtr("  http://10.0.0.5:7880  "), strPtr("http://10.0.0.5:7880"), false},
		{"missing scheme", strPtr("livekit.example.com"), nil, true},
		{"unsupported scheme", strPtr("ftp://livekit.example.com"), nil, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lk := &LivekitInfo{ClientHost: tt.input}
			err := validateLivekitInfo(lk)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if (lk.ClientHost == nil) != (tt.want == nil) {
				t.Fatalf("ClientHost = %v, want %v", lk.ClientHost, tt.want)
			}
			if lk.ClientHost != nil && *lk.ClientHost != *tt.want {
				t.Fatalf("ClientHost = %q, want %q", *lk.ClientHost, *tt.want)
			}
		})
	}
}

func TestValidateNatsInfo(t *testing.T) {
	tests := []struct {
		name    string
		input   NatsInfo
		wantErr bool
	}{
		{"valid", NatsInfo{NatsUrls: []string{"nats://localhost:4222"}, NatsWSUrls: []string{"https://example.com/ws"}, NumReplicas: 1}, false},
		{"replicas unset", NatsInfo{NatsUrls: []string{"nats://localhost:4222"}}, false},
		{"missing nats_urls", NatsInfo{}, true},
		{"invalid nats url", NatsInfo{NatsUrls: []string{"localhost:4222"}}, true},
		{"invalid nats scheme", NatsInfo{NatsUrls: []string{"http://localhost:4222"}}, true},
		{"invalid ws url", NatsInfo{NatsUrls: []string{"nats://localhost:4222"}, NatsWSUrls: []string{"nats://example.com/ws"}}, true},
		{"invalid num_replicas", NatsInfo{NatsUrls: []string{"nats://localhost:4222"}, NumReplicas: 2}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateNatsInfo(&tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidateRedisInfo(t *testing.T) {
	tests := []struct {
		name    string
		input   connections.RedisInfo
		wantErr bool
	}{
		{"standalone valid", connections.RedisInfo{Host: "localhost:6379"}, false},
		{"standalone missing port", connections.RedisInfo{Host: "localhost"}, true},
		{"sentinel valid", connections.RedisInfo{MasterName: "mymaster", SentinelAddresses: []string{"host1:26379", "host2:26379"}}, false},
		{"sentinel missing master", connections.RedisInfo{SentinelAddresses: []string{"host1:26379"}}, true},
		{"sentinel invalid address", connections.RedisInfo{MasterName: "mymaster", SentinelAddresses: []string{"host1"}}, true},
		{"cluster valid", connections.RedisInfo{ClusterAddresses: []string{"localhost:7000", "localhost:7001"}}, false},
		{"cluster invalid address", connections.RedisInfo{ClusterAddresses: []string{"localhost"}}, true},
		{"cluster with sentinel", connections.RedisInfo{ClusterAddresses: []string{"localhost:7000"}, SentinelAddresses: []string{"host1:26379"}}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := connections.ValidateRedisInfo(&tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tt.wantErr)
			}
		})
	}
}

func TestDatabaseInfoYAMLSQLite(t *testing.T) {
	t.Run("sqlite settings are unmarshalled", func(t *testing.T) {
		const raw = `
database_info:
  driver_name: sqlite
  db: ./data/plugnmeet.db
  prefix: pnm_
  max_open_conns: 4
  sqlite:
    journal_mode: WAL
    busy_timeout: 5s
    foreign_keys: true
    synchronous: NORMAL
    txlock: immediate
`
		var cnf AppConfig
		if err := yaml.Unmarshal([]byte(raw), &cnf); err != nil {
			t.Fatalf("yaml.Unmarshal: %v", err)
		}
		if cnf.DatabaseInfo.Driver() != connections.DriverNameSQLite {
			t.Fatalf("Driver = %q, want %q", cnf.DatabaseInfo.Driver(), connections.DriverNameSQLite)
		}
		if cnf.DatabaseInfo.DBName != "./data/plugnmeet.db" {
			t.Fatalf("DBName = %q", cnf.DatabaseInfo.DBName)
		}
		if cnf.DatabaseInfo.Prefix != "pnm_" {
			t.Fatalf("Prefix = %q", cnf.DatabaseInfo.Prefix)
		}
		if cnf.DatabaseInfo.MaxOpenConns == nil || *cnf.DatabaseInfo.MaxOpenConns != 4 {
			t.Fatalf("MaxOpenConns = %v", cnf.DatabaseInfo.MaxOpenConns)
		}
		s := cnf.DatabaseInfo.SQLite
		if s == nil {
			t.Fatal("SQLite settings are nil")
		}
		if s.JournalMode == nil || *s.JournalMode != "WAL" {
			t.Fatalf("JournalMode = %v", s.JournalMode)
		}
		if s.BusyTimeout == nil || *s.BusyTimeout != 5*time.Second {
			t.Fatalf("BusyTimeout = %v", s.BusyTimeout)
		}
		if s.ForeignKeys == nil || !*s.ForeignKeys {
			t.Fatalf("ForeignKeys = %v", s.ForeignKeys)
		}
		if s.Synchronous == nil || *s.Synchronous != "NORMAL" {
			t.Fatalf("Synchronous = %v", s.Synchronous)
		}
		if s.TxLock == nil || *s.TxLock != "immediate" {
			t.Fatalf("TxLock = %v", s.TxLock)
		}
	})

	t.Run("empty driver_name defaults to mysql", func(t *testing.T) {
		var cnf AppConfig
		if err := yaml.Unmarshal([]byte("database_info:\n  host: localhost\n  port: 3306\n  db: plugnmeet\n"), &cnf); err != nil {
			t.Fatalf("yaml.Unmarshal: %v", err)
		}
		if got := cnf.DatabaseInfo.Driver(); got != connections.DriverNameMySQL {
			t.Fatalf("Driver = %q, want %q", got, connections.DriverNameMySQL)
		}
	})
}

func TestValidateDatabaseInfo(t *testing.T) {
	tests := []struct {
		name    string
		input   connections.DatabaseInfo
		wantErr bool
	}{
		{"valid", connections.DatabaseInfo{Host: "localhost", Port: 3306, DBName: "plugnmeet"}, false},
		{"missing host", connections.DatabaseInfo{Port: 3306, DBName: "plugnmeet"}, true},
		{"invalid port", connections.DatabaseInfo{Host: "localhost", Port: 0, DBName: "plugnmeet"}, true},
		{"port out of range", connections.DatabaseInfo{Host: "localhost", Port: 70000, DBName: "plugnmeet"}, true},
		{"missing db", connections.DatabaseInfo{Host: "localhost", Port: 3306}, true},
		{"replica inherits port", connections.DatabaseInfo{Host: "localhost", Port: 3306, DBName: "plugnmeet", Replicas: []connections.ReplicaDBInfo{{Host: "replica"}}}, false},
		{"replica missing host", connections.DatabaseInfo{Host: "localhost", Port: 3306, DBName: "plugnmeet", Replicas: []connections.ReplicaDBInfo{{Port: 3306}}}, true},
		{"replica invalid port", connections.DatabaseInfo{Host: "localhost", Port: 3306, DBName: "plugnmeet", Replicas: []connections.ReplicaDBInfo{{Host: "replica", Port: 70000}}}, true},
		{"failover valid", connections.DatabaseInfo{Host: "localhost", Port: 3306, DBName: "plugnmeet", Failover: &connections.FailoverSettings{Hosts: []connections.ReplicaDBInfo{{Host: "db2", Port: 3306}}}}, false},
		{"failover missing host", connections.DatabaseInfo{Host: "localhost", Port: 3306, DBName: "plugnmeet", Failover: &connections.FailoverSettings{Hosts: []connections.ReplicaDBInfo{{Port: 3306}}}}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := connections.ValidateDatabaseInfo(&tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tt.wantErr)
			}
		})
	}
}
