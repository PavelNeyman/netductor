package vpn

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMigrationEgressPreviewParity(t *testing.T) {
	state := t.TempDir()
	etc := t.TempDir()
	t.Setenv("NETDUCTOR_STATE", state)
	t.Setenv("NETDUCTOR_ETC", etc)

	_ = os.MkdirAll(filepath.Join(etc, "svc-paths"), 0o755)
	_ = os.MkdirAll(filepath.Join(state, "secondary"), 0o755)

	peers := map[string]any{
		"version":   1,
		"active_id": "peer-a",
		"peers": []map[string]any{
			{"id": "peer-a", "public_ip": "203.0.113.10", "state": "active"},
			{"id": "peer-b", "public_ip": "203.0.113.20", "state": "prepared"},
		},
	}
	pb, _ := json.Marshal(peers)
	if err := os.WriteFile(filepath.Join(etc, "svc-paths", "peers.json"), pb, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(etc, "preferred_secondary_ip"), []byte("203.0.113.10\n"), 0o600)

	now := time.Now().UTC()
	devs := map[string]any{
		"devices": []map[string]any{
			{
				"name": "a", "public_ip": "203.0.113.10", "pbk": "pbkA", "sid": "sidA",
				"sni": "api.example.com", "singbox_ok": true, "uplink_ok": true,
				"last_seen": now.Format(time.RFC3339Nano),
			},
			{
				"name": "b", "public_ip": "203.0.113.20", "pbk": "", "sid": "",
				"singbox_ok": false, "last_seen": now.Format(time.RFC3339Nano),
			},
		},
	}
	db, _ := json.Marshal(devs)
	if err := os.WriteFile(filepath.Join(state, "secondary", "devices.json"), db, 0o600); err != nil {
		t.Fatal(err)
	}

	rows, issues, pref := MigrationEgressPreview()
	if pref != "203.0.113.10" {
		t.Fatalf("pref %q", pref)
	}
	if len(rows) != 1 || rows[0].PublicIP != "203.0.113.10" || !rows[0].Preferred {
		t.Fatalf("rows %+v", rows)
	}
	if len(issues) != 1 || issues[0].PublicIP != "203.0.113.20" {
		t.Fatalf("issues %+v", issues)
	}
	if issues[0].Reason == "" {
		t.Fatal("empty reason")
	}
}
