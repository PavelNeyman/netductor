package vpn

import (
	"os"
	"strconv"
	"strings"
)

// DefaultClashAPIAddr is loopback-only sing-box clash/stats controller (C11).
// Never bind 0.0.0.0 — channel users and agent scrape 127.0.0.1 only.
const DefaultClashAPIAddr = "127.0.0.1:9090"

// ClashAPIListenAddr returns host:port for experimental.clash_api.external_controller.
// Override: NETDUCTOR_CLASH_API=127.0.0.1:9090 or empty to disable.
func ClashAPIListenAddr() string {
	v := strings.TrimSpace(os.Getenv("NETDUCTOR_CLASH_API"))
	if v == "0" || v == "off" || v == "false" || v == "no" {
		return ""
	}
	if v != "" {
		// force loopback prefix if operator passed bare port
		if !strings.Contains(v, ":") {
			if _, err := strconv.Atoi(v); err == nil {
				return "127.0.0.1:" + v
			}
		}
		if strings.HasPrefix(v, "0.0.0.0:") || strings.HasPrefix(v, "[::]:") || strings.HasPrefix(v, "*:") {
			// refuse non-loopback — rewrite to 127.0.0.1 with same port
			if i := strings.LastIndex(v, ":"); i > 0 {
				return "127.0.0.1" + v[i:]
			}
			return DefaultClashAPIAddr
		}
		return v
	}
	return DefaultClashAPIAddr
}

// ExperimentalClashAPI returns the sing-box "experimental" object, or nil if disabled.
func ExperimentalClashAPI() map[string]any {
	addr := ClashAPIListenAddr()
	if addr == "" {
		return nil
	}
	return map[string]any{
		"clash_api": map[string]any{
			"external_controller": addr,
			// empty secret: localhost only; firewall must deny WAN :9090
			"secret": "",
		},
	}
}

// AttachExperimentalClashAPI sets cfg["experimental"] when enabled (idempotent for Apply).
func AttachExperimentalClashAPI(cfg map[string]any) {
	if cfg == nil {
		return
	}
	exp := ExperimentalClashAPI()
	if exp == nil {
		return
	}
	cfg["experimental"] = exp
}

// AttachClientExperimentalClashAPI sets clash_api for *client* profiles (SFI/SFM JSON).
// Always 127.0.0.1 — never NETDUCTOR_CLASH_API from the primary host (server apply uses AttachExperimentalClashAPI).
// Disable for a generated profile: NETDUCTOR_CLIENT_CLASH_API=off.
func AttachClientExperimentalClashAPI(cfg map[string]any) {
	if cfg == nil {
		return
	}
	v := strings.TrimSpace(os.Getenv("NETDUCTOR_CLIENT_CLASH_API"))
	if v == "0" || v == "off" || v == "false" || v == "no" {
		return
	}
	addr := DefaultClashAPIAddr
	if v != "" {
		// optional override still forced to loopback
		if !strings.Contains(v, ":") {
			if _, err := strconv.Atoi(v); err == nil {
				addr = "127.0.0.1:" + v
			}
		} else if strings.HasPrefix(v, "127.0.0.1:") || strings.HasPrefix(v, "localhost:") {
			addr = v
		}
		// ignore non-loopback overrides
	}
	cfg["experimental"] = map[string]any{
		"clash_api": map[string]any{
			"external_controller": addr,
			"secret":              "",
		},
		// Cache remote rule-sets (geoip) across restarts — recommended with type=remote.
		"cache_file": map[string]any{
			"enabled": true,
		},
	}
}

// AttachClientRuleSetCache enables experimental.cache_file for remote rule-sets without clash_api.
func AttachClientRuleSetCache(cfg map[string]any) {
	if cfg == nil {
		return
	}
	exp, _ := cfg["experimental"].(map[string]any)
	if exp == nil {
		exp = map[string]any{}
	}
	exp["cache_file"] = map[string]any{"enabled": true}
	cfg["experimental"] = exp
}
