package edge

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/PavelNeyman/netductor/internal/paths"
	"github.com/PavelNeyman/netductor/internal/policy"
	"github.com/PavelNeyman/netductor/internal/secreq"
	"github.com/PavelNeyman/netductor/internal/statefile"
	"github.com/PavelNeyman/netductor/internal/version"
)

// completeCmdSaveHook, when set (tests only), is called instead of saving the command queue
// after filtering out the completed command. Non-nil error simulates a partial failure after
// the result line was already synced.
var completeCmdSaveHook func(deviceID, cmdID string, wrap any) error

var mu sync.Mutex

// MinAgentVersion is the floor for edge agents (M20). Older agents remain enrolled
// but are flagged in Extra for UI/doctor; full feature parity is not assumed.
const MinAgentVersion = "0.9.700"

const (
	StatusPending  = "pending"
	StatusApproved = "approved"
	StatusDenied   = "denied"
	StatusRevoked  = "revoked"
)

func ensure() error {
	return os.MkdirAll(paths.EdgeDir(), 0o700)
}

// BootstrapToken — shared secret only for enroll (not full access).
func BootstrapToken() string {
	// R-2: bootstrap is a dedicated secret — do not fall back to legacy edge_token
	// (that would expand a weaker/older secret into enroll authority).
	b, err := os.ReadFile(filepath.Join(paths.EtcDir(), "secrets", "edge_bootstrap_token"))
	if err != nil {
		return ""
	}
	return string(bytesTrim(b))
}

// writeBootstrapTokenFile writes edge_bootstrap_token with 0600 and secrets dir 0700.
func writeBootstrapTokenFile(tok string) error {
	dir := filepath.Join(paths.EtcDir(), "secrets")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("secrets dir chmod: %w", err)
	}
	path := filepath.Join(dir, "edge_bootstrap_token")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(tok+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("bootstrap tmp chmod: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("bootstrap chmod: %w", err)
	}
	return nil
}

// EnsureBootstrapToken creates a cryptographically random bootstrap secret (≥32 bytes
// hex = 64 chars) at secrets/edge_bootstrap_token with 0600 if missing or too short.
// Always enforces 0600/0700 on existing material.
func EnsureBootstrapToken() (string, error) {
	cur := strings.TrimSpace(BootstrapToken())
	if len(cur) >= 32 {
		path := filepath.Join(paths.EtcDir(), "secrets", "edge_bootstrap_token")
		dir := filepath.Join(paths.EtcDir(), "secrets")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return "", fmt.Errorf("secrets dir chmod: %w", err)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			return "", fmt.Errorf("bootstrap chmod: %w", err)
		}
		return cur, nil
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(b[:])
	if err := writeBootstrapTokenFile(tok); err != nil {
		return "", err
	}
	return tok, nil
}

// RotateBootstrapToken forces a new bootstrap secret (invalidates offline packs until re-prep).
func RotateBootstrapToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(b[:])
	if err := writeBootstrapTokenFile(tok); err != nil {
		return "", err
	}
	return tok, nil
}

func Token() string {
	b, err := os.ReadFile(paths.EdgeTokenFile())
	if err != nil {
		return ""
	}
	return string(bytesTrim(b))
}

func bytesTrim(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r' || b[len(b)-1] == ' ') {
		b = b[:len(b)-1]
	}
	return b
}

func constEq(a, b string) bool {
	return secreq.Eq(a, b)
}

func bearerRaw(auth string) string {
	const p = "Bearer "
	if len(auth) > len(p) && auth[:len(p)] == p {
		return auth[len(p):]
	}
	return ""
}

// ValidBearer: approved per-device token only (no global edge_token).
func ValidBearer(auth string) bool {
	raw := bearerRaw(auth)
	if raw == "" || len(raw) < 32 {
		return false
	}
	mu.Lock()
	defer mu.Unlock()
	m, err := loadDevices()
	if err != nil {
		return false
	}
	for _, d := range m {
		if d.DeviceToken != "" && constEq(raw, d.DeviceToken) && d.Status == StatusApproved {
			return true
		}
	}
	return false
}

// DeviceIDFromAuth returns device_id if auth is an *approved* device token (R-6).
// Revoked/pending/denied tokens do not map to an identity for agent APIs.
func DeviceIDFromAuth(auth string) string {
	raw := bearerRaw(auth)
	if raw == "" || len(raw) < 32 {
		return ""
	}
	mu.Lock()
	defer mu.Unlock()
	m, err := loadDevices()
	if err != nil {
		return ""
	}
	for id, d := range m {
		if d.DeviceToken != "" && constEq(raw, d.DeviceToken) && d.Status == StatusApproved {
			return id
		}
	}
	return ""
}

func ValidBootstrap(auth string) bool {
	raw := bearerRaw(auth)
	bt := BootstrapToken()
	if raw == "" || bt == "" || len(bt) < 32 {
		return false
	}
	return constEq(raw, bt)
}

// RequireApproved: device token must map to approved device_id matching claim.
func RequireApproved(auth, deviceID string) bool {
	raw := bearerRaw(auth)
	if raw == "" || deviceID == "" {
		return false
	}
	mu.Lock()
	defer mu.Unlock()
	m, err := loadDevices()
	if err != nil {
		return false
	}
	d, ok := m[deviceID]
	if !ok {
		return false
	}
	return d.Status == StatusApproved && d.DeviceToken != "" && constEq(raw, d.DeviceToken)
}

// Device is a registered edge host (OpenWrt / MikroTik / …).
type Device struct {
	DeviceID    string `json:"device_id,omitempty"`
	Status      string `json:"status,omitempty"`
	DeviceToken string `json:"device_token,omitempty"`
	// TokenPickup: after Approve, next Enroll may return DeviceToken once (agent onboarding).
	TokenPickup bool           `json:"token_pickup,omitempty"`
	Board       string         `json:"board,omitempty"`
	Hostname    string         `json:"hostname,omitempty"`
	WANIP       string         `json:"wan_ip,omitempty"`
	TemplateID  string         `json:"template_id,omitempty"`
	Overlay     map[string]any `json:"overlay,omitempty"`
	EnrolledAt  int64          `json:"enrolled_at,omitempty"`
	ApprovedAt  int64          `json:"approved_at,omitempty"`
	DeniedAt    int64          `json:"denied_at,omitempty"`
	RevokedAt   int64          `json:"revoked_at,omitempty"`
	LastSeen    int64          `json:"last_seen,omitempty"`
	Healthy     bool           `json:"healthy,omitempty"`
	Agent       string         `json:"agent,omitempty"`
	Arch        string         `json:"arch,omitempty"`
	UptimeSec   float64        `json:"uptime_sec,omitempty"`
	MemPct      float64        `json:"mem_pct,omitempty"`
	GuestActive int            `json:"guest_active,omitempty"`
	DeviceCount int            `json:"device_count,omitempty"`
	LatencyMs   float64        `json:"latency_ms,omitempty"`
	// Extra keeps unknown agent fields without losing them on disk.
	Extra map[string]any `json:"extra,omitempty"`
	// Access policy (docs/PLAN-SERVICE-ACCESS-POLICY.md) — not mixed with VPN Users UI.
	AllowInternet *bool    `json:"allow_internet,omitempty"`
	Services      []string `json:"services,omitempty"`
	ServicesMode  string   `json:"services_mode,omitempty"`
	PolicyAt      string   `json:"policy_updated_at,omitempty"`
	PolicyBy      string   `json:"policy_updated_by,omitempty"`
	// Facts is last probed/reported capability snapshot (UI card + plan).
	Facts   *DeviceFacts `json:"facts,omitempty"`
	FactsAt int64        `json:"facts_at,omitempty"`
}

func devicesPath() string  { return filepath.Join(paths.EdgeDir(), "devices.json") }
func commandsPath() string { return filepath.Join(paths.EdgeDir(), "commands.json") }
func resultsPath() string  { return filepath.Join(paths.EdgeDir(), "results.jsonl") }

// loadDevices returns the device map. Missing file → empty map (clean install).
// Read/JSON errors are returned (R-1) so callers do not overwrite a corrupt registry with {}.
func loadDevices() (map[string]Device, error) {
	_ = ensure()
	var wrap struct {
		Devices map[string]Device `json:"devices"`
	}
	err := statefile.LoadJSON(devicesPath(), &wrap)
	if statefile.IsNotExist(err) {
		return map[string]Device{}, nil
	}
	if err != nil {
		return nil, err
	}
	if wrap.Devices == nil {
		return map[string]Device{}, nil
	}
	changed := false
	for id, d := range wrap.Devices {
		if migrateDevicePolicy(&d) {
			wrap.Devices[id] = d
			changed = true
		}
	}
	if changed {
		if err := saveDevices(wrap.Devices); err != nil {
			return nil, err
		}
	}
	return wrap.Devices, nil
}

func saveDevices(m map[string]Device) error {
	_ = ensure()
	return statefile.SaveJSON(devicesPath(), map[string]any{"devices": m})
}

func strFrom(payload map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := payload[k]; ok {
			switch t := v.(type) {
			case string:
				return t
			}
		}
	}
	return ""
}

func floatFrom(payload map[string]any, keys ...string) float64 {
	for _, key := range keys {
		v, ok := payload[key]
		if !ok {
			continue
		}
		switch t := v.(type) {
		case float64:
			return t
		case int:
			return float64(t)
		case int64:
			return float64(t)
		}
	}
	return 0
}

func mergePayload(d *Device, payload map[string]any) {
	if s := strFrom(payload, "board"); s != "" {
		d.Board = s
	}
	if s := strFrom(payload, "hostname"); s != "" {
		d.Hostname = s
	}
	if s := strFrom(payload, "wan_ip"); s != "" {
		d.WANIP = s
	}
	if s := strFrom(payload, "agent", "version", "agent_version", "agent_ver"); s != "" {
		d.Agent = s
		if version.Less(s, MinAgentVersion) {
			if d.Extra == nil {
				d.Extra = map[string]any{}
			}
			d.Extra["agent_below_min"] = true
			d.Extra["agent_min"] = MinAgentVersion
		} else if d.Extra != nil {
			delete(d.Extra, "agent_below_min")
			delete(d.Extra, "agent_min")
		}
	}
	if s := strFrom(payload, "arch", "goarch"); s != "" {
		d.Arch = s
	}
	if v := floatFrom(payload, "uptime_sec"); v > 0 {
		d.UptimeSec = v
	}
	if v := floatFrom(payload, "mem_pct"); v > 0 {
		d.MemPct = v
	}
	if v := floatFrom(payload, "guest_active", "guests"); v > 0 {
		d.GuestActive = int(v)
	}
	if v := floatFrom(payload, "device_count", "devices", "clients"); v > 0 {
		d.DeviceCount = int(v)
	}
	if v := floatFrom(payload, "latency_ms", "rtt_ms"); v > 0 {
		d.LatencyMs = v
	}
	if raw, ok := payload["facts"]; ok && raw != nil {
		b, err := json.Marshal(raw)
		if err == nil {
			var f DeviceFacts
			if json.Unmarshal(b, &f) == nil {
				d.Facts = &f
				d.FactsAt = time.Now().Unix()
				if f.Board != "" && d.Board == "" {
					d.Board = f.Board
				}
				if f.Arch != "" && d.Arch == "" {
					d.Arch = f.Arch
				}
			}
		}
	}
	// stash unknown keys
	known := map[string]bool{
		"device_id": true, "status": true, "device_token": true, "board": true,
		"hostname": true, "wan_ip": true, "template_id": true, "overlay": true,
		"enrolled_at": true, "approved_at": true, "denied_at": true, "revoked_at": true,
		"last_seen": true, "healthy": true, "agent": true, "arch": true, "goarch": true, "version": true, "agent_version": true, "agent_ver": true, "uptime_sec": true, "mem_pct": true,
		"guest_active": true, "guests": true, "device_count": true, "devices": true, "clients": true, "latency_ms": true, "rtt_ms": true,
		"extra": true, "facts": true, "facts_at": true,
	}
	for k, v := range payload {
		if known[k] {
			continue
		}
		if d.Extra == nil {
			d.Extra = map[string]any{}
		}
		d.Extra[k] = v
	}
}

// Enroll registers or refreshes pending device. deviceToken is always empty (R-05/H-1):
// personal tokens come from Approve/Reissue/Rotate (operator) or PeekPickupToken (recovery API).
func Enroll(payload map[string]any) (status, deviceToken string, isNew bool) {
	mu.Lock()
	defer mu.Unlock()
	m, err := loadDevices()
	if err != nil {
		return "error", "", false
	}
	did, _ := payload["device_id"].(string)
	if did == "" {
		did = "unknown"
	}
	existing, ok := m[did]
	now := time.Now().Unix()
	if ok {
		st := existing.Status
		if st == StatusApproved {
			mergePayload(&existing, payload)
			existing.LastSeen = now
			existing.DeviceID = did
			// R-05: Enroll never returns personal token. Pickup is via PeekPickupToken
			// on the recovery-code API path only (shared bootstrap never sees it).
			m[did] = existing
			if err := saveDevices(m); err != nil {
				return "error", "", false
			}
			return StatusApproved, "", false
		}
		if st == StatusDenied || st == StatusRevoked {
			existing.LastSeen = now
			m[did] = existing
			if err := saveDevices(m); err != nil {
				return "error", "", false
			}
			return st, "", false
		}
		mergePayload(&existing, payload)
		existing.Status = StatusPending
		existing.LastSeen = now
		existing.DeviceID = did
		m[did] = existing
		if err := saveDevices(m); err != nil {
			return "error", "", false
		}
		return StatusPending, "", false
	}
	row := Device{DeviceID: did, Status: StatusPending, EnrolledAt: now, LastSeen: now}
	mergePayload(&row, payload)
	m[did] = row
	if err := saveDevices(m); err != nil {
		return "error", "", false
	}
	return StatusPending, "", true
}

func Approve(deviceID string) (deviceToken string, err error) {
	mu.Lock()
	defer mu.Unlock()
	m, err := loadDevices()
	if err != nil {
		return "", err
	}
	d, ok := m[deviceID]
	if !ok {
		return "", fmt.Errorf("unknown device")
	}
	if d.Status == StatusApproved {
		return d.DeviceToken, nil
	}
	tok := d.DeviceToken
	if tok == "" {
		tok = randomToken(32)
	}
	d.Status = StatusApproved
	d.DeviceToken = tok
	d.TokenPickup = true // agent may Enroll once to receive token
	d.ApprovedAt = time.Now().Unix()
	d.DeviceID = deviceID
	m[deviceID] = d
	if err := saveDevices(m); err != nil {
		return "", err
	}
	return tok, nil
}

// ConfirmTokenPickup clears the one-shot flag after the agent persisted device_token.
// Auth: personal device token only (not bootstrap).
// PeekPickupToken returns the personal token only while TokenPickup is armed.
// Does not clear the flag — ConfirmTokenPickup does after agent persisted the token.
// Callers must gate this on recovery-code (or operator) auth — never bootstrap.
func PeekPickupToken(deviceID string) string {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return ""
	}
	mu.Lock()
	defer mu.Unlock()
	m, err := loadDevices()
	if err != nil {
		return ""
	}
	d, ok := m[deviceID]
	if !ok || d.Status != StatusApproved || !d.TokenPickup || d.DeviceToken == "" {
		return ""
	}
	return d.DeviceToken
}

func ConfirmTokenPickup(deviceID, deviceToken string) error {
	deviceID = strings.TrimSpace(deviceID)
	deviceToken = strings.TrimSpace(deviceToken)
	if deviceID == "" || deviceToken == "" {
		return fmt.Errorf("device_id and token required")
	}
	mu.Lock()
	defer mu.Unlock()
	m, err := loadDevices()
	if err != nil {
		return err
	}
	d, ok := m[deviceID]
	if !ok {
		return fmt.Errorf("unknown device")
	}
	if d.Status != StatusApproved {
		return fmt.Errorf("device not approved")
	}
	if d.DeviceToken == "" || !constEq(d.DeviceToken, deviceToken) {
		return fmt.Errorf("token mismatch")
	}
	d.TokenPickup = false
	m[deviceID] = d
	return saveDevices(m)
}

// ReissueToken re-arms TokenPickup with the same DeviceToken (lost agent file / reinstall).
// Does not rotate the secret — use RotateDeviceToken after compromise.
func ReissueToken(deviceID string) (deviceToken string, err error) {
	mu.Lock()
	defer mu.Unlock()
	m, err := loadDevices()
	if err != nil {
		return "", err
	}
	d, ok := m[deviceID]
	if !ok {
		return "", fmt.Errorf("unknown device")
	}
	if d.Status != StatusApproved {
		return "", fmt.Errorf("device not approved")
	}
	if d.DeviceToken == "" {
		d.DeviceToken = randomToken(32)
	}
	d.TokenPickup = true
	m[deviceID] = d
	if err := saveDevices(m); err != nil {
		return "", err
	}
	return d.DeviceToken, nil
}

// RotateDeviceToken invalidates the previous personal token and arms pickup of a new one.
func RotateDeviceToken(deviceID string) (deviceToken string, err error) {
	mu.Lock()
	defer mu.Unlock()
	m, err := loadDevices()
	if err != nil {
		return "", err
	}
	d, ok := m[deviceID]
	if !ok {
		return "", fmt.Errorf("unknown device")
	}
	if d.Status != StatusApproved {
		return "", fmt.Errorf("device not approved")
	}
	d.DeviceToken = randomToken(32)
	d.TokenPickup = true
	m[deviceID] = d
	if err := saveDevices(m); err != nil {
		return "", err
	}
	return d.DeviceToken, nil
}

func Deny(deviceID string) error {
	mu.Lock()
	defer mu.Unlock()
	m, err := loadDevices()
	if err != nil {
		return err
	}
	d, ok := m[deviceID]
	if !ok {
		return fmt.Errorf("unknown device")
	}
	d.Status = StatusDenied
	d.DeviceToken = ""
	d.TokenPickup = false
	d.DeniedAt = time.Now().Unix()
	m[deviceID] = d
	return saveDevices(m)
}

func Revoke(deviceID string) error {
	mu.Lock()
	defer mu.Unlock()
	m, err := loadDevices()
	if err != nil {
		return err
	}
	d, ok := m[deviceID]
	if !ok {
		return fmt.Errorf("unknown device")
	}
	d.Status = StatusRevoked
	d.DeviceToken = ""
	d.TokenPickup = false
	d.RevokedAt = time.Now().Unix()
	m[deviceID] = d
	return saveDevices(m)
}

// Delete hard-removes the device from the registry and drops queued commands for it.
// Does not touch mTLS material on disk — caller should RemoveClientMaterial if needed.
func Delete(deviceID string) error {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return fmt.Errorf("device_id required")
	}
	mu.Lock()
	defer mu.Unlock()
	m, err := loadDevices()
	if err != nil {
		return err
	}
	if _, ok := m[deviceID]; !ok {
		return fmt.Errorf("unknown device")
	}
	delete(m, deviceID)
	if err := saveDevices(m); err != nil {
		return err
	}
	purgeDeviceCommandsUnlocked(deviceID)
	return nil
}

func purgeDeviceCommandsUnlocked(deviceID string) {
	var wrap struct {
		Pending []map[string]any `json:"pending"`
	}
	if err := statefile.LoadJSON(commandsPath(), &wrap); err != nil && !statefile.IsNotExist(err) {
		return
	}
	out := wrap.Pending[:0]
	for _, c := range wrap.Pending {
		if did, _ := c["device_id"].(string); did == deviceID {
			continue
		}
		out = append(out, c)
	}
	wrap.Pending = out
	_ = statefile.SaveJSON(commandsPath(), wrap)
}

func Heartbeat(payload map[string]any) {
	mu.Lock()
	defer mu.Unlock()
	m, err := loadDevices()
	if err != nil {
		return
	}
	did, _ := payload["device_id"].(string)
	if did == "" {
		did = "unknown"
	}
	cur, ok := m[did]
	if !ok {
		return
	}
	if cur.Status != StatusApproved {
		cur.LastSeen = time.Now().Unix()
		m[did] = cur
		_ = saveDevices(m)
		return
	}
	mergePayload(&cur, payload)
	cur.LastSeen = time.Now().Unix()
	m[did] = cur
	_ = saveDevices(m)
}

// GetDevice returns a copy of the device without device_token.
func GetDevice(deviceID string) (Device, bool) {
	mu.Lock()
	defer mu.Unlock()
	m, err := loadDevices()
	if err != nil {
		m = map[string]Device{}
	}
	d, ok := m[deviceID]
	if !ok {
		return Device{}, false
	}
	d.DeviceID = deviceID
	d.DeviceToken = ""
	now := time.Now().Unix()
	d.Healthy = d.LastSeen > 0 && (now-d.LastSeen) < 120
	return d, true
}

func ListDevices() []Device {
	mu.Lock()
	defer mu.Unlock()
	m, err := loadDevices()
	if err != nil {
		m = map[string]Device{}
	}
	now := time.Now().Unix()
	out := make([]Device, 0, len(m))
	for id, d := range m {
		d.DeviceID = id
		d.DeviceToken = "" // never leak
		d.Healthy = d.LastSeen > 0 && (now-d.LastSeen) < 120
		out = append(out, d)
	}
	return out
}

func ListPending() []Device {
	var out []Device
	for _, d := range ListDevices() {
		if d.Status == StatusPending {
			out = append(out, d)
		}
	}
	return out
}

var allowedEdgeActions = map[string]bool{
	"ping": true, "status": true, "metrics": true, "logread": true,
	"wifi_reload": true, "network_reload": true,
	"uci_get": true, "uci_show": true, "uci_set": true, "uci_commit": true, "uci_batch": true,
	"config_backup": true, "storage_backup": true, "storage_restore": true, "storage_restore_remote": true, "storage_init_usb": true, "config_restore": true, "apply_template": true, "bootstrap_apply": true,
	"reboot": true, "agent_update": true, "mtls_refresh": true, "sysupgrade": true,
	"dhcp_leases": true, "wifi_clients": true, "dhcp_static": true, "rtsp_probe": true, "nvr_record_start": true, "nvr_record_stop": true, "nvr_record_status": true, "nvr_disk_info": true, "camera_ptz": true,
	"guest_status": true, "guest_grant": true, "guest_revoke": true, "guest_apply_template": true,
	"luci_enable": true, "luci_disable": true, "luci_extend": true, "luci_status": true,
}

func EnqueueCmd(deviceID, action, arg string) string {
	mu.Lock()
	defer mu.Unlock()
	_ = ensure()
	if !allowedEdgeActions[action] {
		return ""
	}
	if st := statusUnlocked(deviceID); st != StatusApproved {
		return "" // unknown, error load, or non-approved → no enqueue
	}
	var wrap struct {
		Pending []map[string]any `json:"pending"`
	}
	if err := statefile.LoadJSON(commandsPath(), &wrap); err != nil && !statefile.IsNotExist(err) {
		return "" // fail-closed: do not wipe corrupt queue
	}
	id := randomID()
	wrap.Pending = append(wrap.Pending, map[string]any{
		"id": id, "device_id": deviceID, "action": action, "arg": arg, "created": time.Now().Unix(),
	})
	if err := statefile.SaveJSON(commandsPath(), wrap); err != nil {
		return ""
	}
	return id
}

func statusUnlocked(deviceID string) string {
	devs, err := loadDevices()
	if err != nil {
		return ""
	}
	d, ok := devs[deviceID]
	if !ok {
		return ""
	}
	return d.Status
}

func PollCommands(deviceID string) []map[string]any {
	mu.Lock()
	defer mu.Unlock()
	if st := statusUnlocked(deviceID); st != StatusApproved {
		return []map[string]any{}
	}
	var wrap struct {
		Pending []map[string]any `json:"pending"`
	}
	if err := statefile.LoadJSON(commandsPath(), &wrap); err != nil && !statefile.IsNotExist(err) {
		return []map[string]any{} // fail-closed: do not dequeue on corrupt/IO error
	}
	const leaseSecs int64 = 120
	now := time.Now().Unix()
	var out []map[string]any
	changed := false
	for i, c := range wrap.Pending {
		if c["device_id"] != deviceID {
			continue
		}
		// Skip active lease (agent still executing / posting result).
		var leased int64
		switch v := c["leased_at"].(type) {
		case float64:
			leased = int64(v)
		case int64:
			leased = v
		}
		if leased > 0 && now-leased < leaseSecs {
			continue
		}
		c["leased_at"] = now
		wrap.Pending[i] = c
		out = append(out, map[string]any{
			"id": c["id"], "device_id": c["device_id"], "action": c["action"], "arg": c["arg"],
			"created": c["created"], "leased_at": now,
		})
		changed = true
	}
	if changed {
		if err := statefile.SaveJSON(commandsPath(), wrap); err != nil {
			return []map[string]any{}
		}
	}
	if out == nil {
		out = []map[string]any{}
	}
	return out
}

// completeCmdUnlockedErr drops a pending command after a durable result is stored.
func completeCmdUnlockedErr(deviceID, cmdID string) error {
	if cmdID == "" || deviceID == "" {
		return nil
	}
	var wrap struct {
		Pending []map[string]any `json:"pending"`
	}
	if err := statefile.LoadJSON(commandsPath(), &wrap); err != nil && !statefile.IsNotExist(err) {
		return err
	}
	rest := make([]map[string]any, 0, len(wrap.Pending))
	for _, c := range wrap.Pending {
		id, _ := c["id"].(string)
		did, _ := c["device_id"].(string)
		if id == cmdID && did == deviceID {
			continue
		}
		rest = append(rest, c)
	}
	wrap.Pending = rest
	if completeCmdSaveHook != nil {
		return completeCmdSaveHook(deviceID, cmdID, wrap)
	}
	return statefile.SaveJSON(commandsPath(), wrap)
}

// WaitCmdResult polls results log until cmd_id appears or timeout.
func WaitCmdResult(cmdID string, timeout time.Duration) (map[string]any, error) {
	if cmdID == "" {
		return nil, fmt.Errorf("empty cmd id")
	}
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, m := range ListResults() {
			id, _ := m["cmd_id"].(string)
			if id == cmdID {
				return m, nil
			}
		}
		time.Sleep(2 * time.Second)
	}
	return nil, fmt.Errorf("timeout waiting for cmd %s", cmdID)
}

func ListResults() []map[string]any {
	mu.Lock()
	defer mu.Unlock()
	b, err := os.ReadFile(resultsPath())
	if err != nil {
		return []map[string]any{}
	}
	var out []map[string]any
	lines := strings.Split(string(b), "\n")
	start := 0
	if len(lines) > 100 {
		start = len(lines) - 100
	}
	for _, line := range lines[start:] {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func CmdResult(payload map[string]any) error {
	mu.Lock()
	defer mu.Unlock()
	_ = ensure()
	did, _ := payload["device_id"].(string)
	cid, _ := payload["cmd_id"].(string)
	did = strings.TrimSpace(did)
	cid = strings.TrimSpace(cid)
	// Idempotent by (device_id, cmd_id): if result already durable, never append again —
	// only retry completing the queue (even if the command is still pending).
	if cid != "" && did != "" {
		if resultExistsForDeviceUnlocked(did, cid) {
			pending, err := pendingCmdExistsUnlocked(did, cid)
			if err != nil {
				return fmt.Errorf("cmd queue read: %w", err)
			}
			if pending {
				return completeCmdUnlockedErr(did, cid)
			}
			return nil
		}
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(resultsPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	line := append(b, 10) // newline
	n, err := f.Write(line)
	if err != nil {
		_ = f.Close()
		return err
	}
	if n < len(line) {
		_ = f.Close()
		return fmt.Errorf("short write to results")
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("sync results: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close results: %w", err)
	}
	if err := completeCmdUnlockedErr(did, cid); err != nil {
		// Result is on disk; caller may retry — complete path is idempotent via resultExists.
		return err
	}
	return nil
}

func pendingCmdExistsUnlocked(deviceID, cmdID string) (bool, error) {
	var wrap struct {
		Pending []map[string]any `json:"pending"`
	}
	if err := statefile.LoadJSON(commandsPath(), &wrap); err != nil {
		if statefile.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	for _, c := range wrap.Pending {
		id, _ := c["id"].(string)
		did, _ := c["device_id"].(string)
		if id == cmdID && did == deviceID {
			return true, nil
		}
	}
	return false, nil
}

func resultExistsForDeviceUnlocked(deviceID, cmdID string) bool {
	b, err := os.ReadFile(resultsPath())
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) != nil {
			continue
		}
		id, _ := m["cmd_id"].(string)
		did, _ := m["device_id"].(string)
		if id == cmdID && did == deviceID {
			return true
		}
	}
	return false
}

func deviceDir(id string) string {
	safe := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, id)
	return filepath.Join(paths.EdgeDir(), safe)
}

func ListBackups(deviceID string) []map[string]any {
	dir := filepath.Join(deviceDir(deviceID), "backups")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []map[string]any{}
	}
	var out []map[string]any
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, map[string]any{
			"name": e.Name(),
			"size": info.Size(),
			"mod":  info.ModTime().Unix(),
		})
	}
	return out
}

func BackupPath(deviceID, name string) (string, error) {
	if name == "" || strings.Contains(name, "..") || strings.Contains(name, "/") || strings.Contains(name, "\\") || strings.Contains(name, ":") {
		return "", fmt.Errorf("invalid name")
	}
	for _, r := range name {
		if r < 32 {
			return "", fmt.Errorf("invalid name")
		}
	}
	path := filepath.Join(deviceDir(deviceID), "backups", name)
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	return path, nil
}

func ListMetricsTail(deviceID string, max int) []map[string]any {
	if max <= 0 {
		max = 50
	}
	path := filepath.Join(deviceDir(deviceID), "metrics.jsonl")
	b, err := os.ReadFile(path)
	if err != nil {
		return []map[string]any{}
	}
	lines := strings.Split(string(b), "\n")
	start := 0
	if len(lines) > max {
		start = len(lines) - max
	}
	var out []map[string]any
	for _, line := range lines[start:] {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func SaveBackup(deviceID string, r io.Reader) (string, error) {
	mu.Lock()
	defer mu.Unlock()
	dir := filepath.Join(deviceDir(deviceID), "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := time.Now().UTC().Format("20060102-150405") + ".tar.gz"
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	// cap backup upload (50 MiB)
	if _, err := io.Copy(f, io.LimitReader(r, 50<<20)); err != nil {
		return "", err
	}
	return path, nil
}

func SaveMetrics(deviceID string, payload map[string]any) error {
	mu.Lock()
	defer mu.Unlock()
	dir := deviceDir(deviceID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, "metrics.jsonl")
	b, _ := json.Marshal(payload)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(b, '\n'))
	return err
}

func randomID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = io.ReadFull(rand.Reader, b)
	return hex.EncodeToString(b)
}

func migrateDevicePolicy(d *Device) bool {
	changed := false
	if d.AllowInternet == nil {
		v := true
		d.AllowInternet = &v
		changed = true
	}
	if d.Services == nil {
		d.Services = []string{}
		changed = true
	}
	if d.ServicesMode == "" {
		d.ServicesMode = "list"
		changed = true
	}
	return changed
}

// GetDevicePolicy returns access policy for an edge device.
func GetDevicePolicy(deviceID string) (policy.AccessPolicy, error) {
	m, err := loadDevices()
	if err != nil {
		m = map[string]Device{}
	}
	d, ok := m[deviceID]
	if !ok {
		// try match DeviceID field
		for id, x := range m {
			if x.DeviceID == deviceID || id == deviceID {
				d = x
				ok = true
				deviceID = id
				break
			}
		}
	}
	if !ok {
		return policy.AccessPolicy{}, fmt.Errorf("device not found: %s", deviceID)
	}
	_ = migrateDevicePolicy(&d)
	p := policy.DefaultEdgePolicy()
	if d.AllowInternet != nil {
		p.AllowInternet = *d.AllowInternet
	}
	p.Services = append([]string{}, d.Services...)
	p.ServicesMode = d.ServicesMode
	p.UpdatedAt = d.PolicyAt
	p.UpdatedBy = d.PolicyBy
	p.Normalize()
	return p, nil
}

// SetDevicePolicy stores edge device access policy.
func SetDevicePolicy(deviceID string, p policy.AccessPolicy, by string) error {
	cat, _ := policy.EnsureCatalog()
	p.Normalize()
	if err := p.Validate(cat); err != nil {
		return err
	}
	p.Touch(by)
	m, err := loadDevices()
	if err != nil {
		m = map[string]Device{}
	}
	key := deviceID
	d, ok := m[key]
	if !ok {
		for id, x := range m {
			if x.DeviceID == deviceID || id == deviceID {
				key, d, ok = id, x, true
				break
			}
		}
	}
	if !ok {
		return fmt.Errorf("device not found: %s", deviceID)
	}
	ai := p.AllowInternet
	d.AllowInternet = &ai
	d.Services = append([]string{}, p.Services...)
	d.ServicesMode = p.ServicesMode
	d.PolicyAt = p.UpdatedAt
	d.PolicyBy = p.UpdatedBy
	m[key] = d
	if err := saveDevices(m); err != nil {
		return err
	}
	_, _ = policy.ApplyRoutes()
	return nil
}
