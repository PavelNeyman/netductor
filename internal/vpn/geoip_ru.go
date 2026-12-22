package vpn

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// LocalGeoIPRUPath is the on-disk RU geoip rule-set used by primary ru-exit and secondary route.
const LocalGeoIPRUPath = "/var/lib/netductor/geoip-ru.srs"

const geoIPRUURL = "https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-ru.srs"

// EnsureLocalGeoIPRU downloads geoip-ru.srs via host curl if missing or empty.
// Fail-soft callers ignore the error. Must not be fetched by sing-box at start (SP may be down).
func EnsureLocalGeoIPRU() error {
	if st, err := os.Stat(LocalGeoIPRUPath); err == nil && st.Size() > 0 {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(LocalGeoIPRUPath), 0o755); err != nil {
		return err
	}
	cmd := exec.Command("curl", "-fsSL", "--http1.1", "--retry", "2", "--proto", "=https", "--proto-redir", "=https",
		"-o", LocalGeoIPRUPath, geoIPRUURL)
	out, err := cmd.CombinedOutput()
	if err != nil {
		os.Remove(LocalGeoIPRUPath)
		return fmt.Errorf("geoip-ru fetch: %v: %s", err, strings.TrimSpace(string(out)))
	}
	st, err := os.Stat(LocalGeoIPRUPath)
	if err != nil || st.Size() == 0 {
		os.Remove(LocalGeoIPRUPath)
		return fmt.Errorf("geoip-ru fetch: empty file")
	}
	return nil
}
