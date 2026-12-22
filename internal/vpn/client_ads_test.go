package vpn

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCompileClientAdsSRSLib(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "ads-source.json")
	body := []byte(`{"version":2,"rules":[{"domain_suffix":["doubleclick.net","ads.example"]}]}` + "\n")
	if err := os.WriteFile(src, body, 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "ads-reject.srs")
	if err := compileClientAdsSRSLib(src, out); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 4 || string(b[:3]) != "SRS" {
		t.Fatalf("bad srs header len=%d", len(b))
	}
}
