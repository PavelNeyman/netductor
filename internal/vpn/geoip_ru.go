package vpn

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// LocalGeoIPRUPath is the on-disk RU geoip rule-set used by primary ru-exit and secondary route.
const LocalGeoIPRUPath = "/var/lib/netductor/geoip-ru.srs"

const geoIPRUURL = "https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-ru.srs"

// geoIPRUMaxAge — re-fetch when existing file is older than this (L4).
const geoIPRUMaxAge = 7 * 24 * time.Hour

// EnsureLocalGeoIPRU downloads geoip-ru.srs via host curl if missing, empty, or stale.
// Fail-soft callers ignore the error. Must not be fetched by sing-box at start (SP may be down).
func EnsureLocalGeoIPRU() error {
	if st, err := os.Stat(LocalGeoIPRUPath); err == nil && st.Size() > 0 {
		if time.Since(st.ModTime()) < geoIPRUMaxAge {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(LocalGeoIPRUPath), 0o755); err != nil {
		return err
	}
	tmp := LocalGeoIPRUPath + ".tmp"
	_ = os.Remove(tmp)
	cmd := exec.Command("curl", "-fsSL", "--http1.1", "--retry", "2", "--proto", "=https", "--proto-redir", "=https",
		"-o", tmp, geoIPRUURL)
	out, err := cmd.CombinedOutput()
	if err != nil {
		_ = os.Remove(tmp)
		// Keep previous file if refresh failed.
		if st, e := os.Stat(LocalGeoIPRUPath); e == nil && st.Size() > 0 {
			return fmt.Errorf("geoip-ru refresh: %v: %s (kept previous)", err, strings.TrimSpace(string(out)))
		}
		return fmt.Errorf("geoip-ru fetch: %v: %s", err, strings.TrimSpace(string(out)))
	}
	st, err := os.Stat(tmp)
	if err != nil || st.Size() == 0 {
		_ = os.Remove(tmp)
		if st2, e := os.Stat(LocalGeoIPRUPath); e == nil && st2.Size() > 0 {
			return fmt.Errorf("geoip-ru refresh: empty download (kept previous)")
		}
		return fmt.Errorf("geoip-ru fetch: empty file")
	}
	if err := os.Rename(tmp, LocalGeoIPRUPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
