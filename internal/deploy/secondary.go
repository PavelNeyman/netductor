package deploy

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/PavelNeyman/netductor/internal/ndconfig"
	"github.com/PavelNeyman/netductor/internal/secondary"
	"github.com/PavelNeyman/netductor/internal/svcpaths"
	"github.com/PavelNeyman/netductor/internal/version"
)

// SecondaryOpts — provision RU secondary from operator workstation (Mac).
//
// Path (locked):
//  1. Mac → primary SSH (key): prepare-pack (IssueToken + mTLS + VPN bundle) — no primary→secondary SSH
//  2. Mac → secondary SSH (password once): install pubkey, binary, secrets, join, harden-last
//
// Agent then talks primary :8789 over mTLS. Mac private key never stored on primary or secondary.
type SecondaryOpts struct {
	PrimaryHost          string
	PrimaryUser          string
	PrimaryKey           string // Mac private key path (pubkey = path+".pub")
	PrimaryKeyPassphrase string
	// PrimarySSHPort is the SSH port on primary. 0 means 52222.
	PrimarySSHPort  int
	SecondaryHost   string
	SecondaryUser   string
	SecondaryPass   string
	SecondarySSHKey string // resume: key already on secondary. Empty uses PrimaryKey.
	// SSHMode: "initial" (port 22 + password) or "resume" (port 52222 + key).
	// Empty: password-only → initial; key-only → resume; both → error.
	SSHMode        string
	SNI            string
	OperatorPubKey string
	// ForceReinstall: operator already verified host-key rotation — pass through to Go TOFU forget.
	ForceReinstall bool
	// Promote is rejected. Traffic test is a separate operator step; deploy must not promote.
	Promote bool
	// PeerID overrides the default peer-<ip>. Required after a removed peer reused the same IP.
	PeerID string
	// Region is CF-14 placement (ru-msk). Written on primary after successful deploy.
	Region string
	// ViaPrimary is ignored (deprecated). Always Mac-direct.
	ViaPrimary bool
}

const (
	SSHModeInitial = "initial"
	SSHModeResume  = "resume"
)

// ResolveSecondarySSH picks provision port and auth from mode.
// initial: 22 + password. resume: 52222 + key (SecondarySSHKey or PrimaryKey).
// Empty mode infers from which credential is set. Both set without mode is an error.
func ResolveSecondarySSH(o SecondaryOpts) (mode string, port int, key string, err error) {
	mode = strings.ToLower(strings.TrimSpace(o.SSHMode))
	hasPass := strings.TrimSpace(o.SecondaryPass) != ""
	hasKey := strings.TrimSpace(o.SecondarySSHKey) != ""
	switch mode {
	case "", SSHModeInitial:
		if mode == "" {
			if hasKey && !hasPass {
				mode = SSHModeResume
			} else if hasPass && !hasKey {
				mode = SSHModeInitial
			} else if hasPass && hasKey {
				return "", 0, "", fmt.Errorf("secondary password and SSH key both set — set ssh_mode=initial or resume")
			} else {
				return "", 0, "", fmt.Errorf("secondary password (initial) or SSH key (resume) required")
			}
		}
	case SSHModeResume:
	default:
		return "", 0, "", fmt.Errorf("ssh_mode %q: want initial or resume", o.SSHMode)
	}
	if mode == SSHModeResume {
		key = strings.TrimSpace(o.SecondarySSHKey)
		if key == "" {
			key = strings.TrimSpace(o.PrimaryKey)
		}
		if key == "" {
			return "", 0, "", fmt.Errorf("resume deploy needs secondary SSH key (or primary key)")
		}
		return mode, 52222, key, nil
	}
	if !hasPass {
		return "", 0, "", fmt.Errorf("initial deploy needs secondary root password")
	}
	sep := strings.TrimSpace(o.SecondarySSHKey)
	if sep != "" && sep != strings.TrimSpace(o.PrimaryKey) {
		return "", 0, "", fmt.Errorf("initial deploy installs the primary operator key; a separate secondary_ssh_key is only valid in resume")
	}
	return SSHModeInitial, 22, "", nil
}

// secondaryDialKey is the key for every SSH/SCP to the secondary host.
// Primary connections stay on PrimaryKey. Same key may share the primary passphrase.
func secondaryDialKey(o SecondaryOpts) (path, pass string) {
	path = strings.TrimSpace(o.SecondarySSHKey)
	if path == "" {
		path = o.PrimaryKey
	}
	if path == o.PrimaryKey {
		pass = o.PrimaryKeyPassphrase
	}
	return
}

func secondaryKeyPass(o SecondaryOpts) string {
	if o.SecondarySSHKey == "" || o.SecondarySSHKey == o.PrimaryKey {
		return o.PrimaryKeyPassphrase
	}
	return ""
}

func requirePublicIPv4(host string) error {
	return requirePublicIPv4Role("secondary host", host)
}

func requirePublicIPv4Role(role, host string) error {
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil {
		return fmt.Errorf("%s must be a public IPv4 address (got %q); hostnames are not accepted for service-plane peer identity", role, host)
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return fmt.Errorf("%s IPv6 is not supported for service-plane peer identity yet (got %q)", role, host)
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast() || nonPublicIPv4(ip4) {
		return fmt.Errorf("%s %q is not a public IPv4 (private, CGNAT, documentation, benchmark, or reserved)", role, host)
	}
	return nil
}

// nonPublicIPv4 covers special-purpose ranges IsPrivate/IsLoopback miss.
// 100.64/10 CGNAT, TEST-NET-1/2/3, 198.18/15 benchmark, 240/4 reserved.
func nonPublicIPv4(ip net.IP) bool {
	var blocked = []string{
		"0.0.0.0/8",
		"100.64.0.0/10",
		"192.0.0.0/24",
		"192.0.2.0/24",
		"192.88.99.0/24",
		"198.18.0.0/15",
		"198.51.100.0/24",
		"203.0.113.0/24",
		"240.0.0.0/4",
	}
	for _, c := range blocked {
		_, n, err := net.ParseCIDR(c)
		if err == nil && n.Contains(ip) {
			return true
		}
	}
	return false
}

// peerMaterialSCP is the subset of svc-paths material JSON needed before SCP to secondary.
type peerMaterialSCP struct {
	PeerID  string `json:"peer_id"`
	Slot    int    `json:"slot"`
	AddrPSP string `json:"addr_p_sp"`
	AddrSSP string `json:"addr_s_sp"`
	AddrPPS string `json:"addr_p_ps"`
	AddrSPS string `json:"addr_s_ps"`
	IfaceSP string `json:"iface_sp"`
	IfacePS string `json:"iface_ps"`
	PortSP  int    `json:"port_sp"`
	PortPS  int    `json:"port_ps"`
	WSSSP   int    `json:"wss_sp"`
	WSSPS   int    `json:"wss_ps"`
}

// materialJSONForSCP overlays validated slot defaults onto the original material.
// peerMaterialSCP has no WireGuard keys; those stay from raw.
func materialJSONForSCP(raw string, mat peerMaterialSCP) ([]byte, error) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return nil, err
	}
	if obj == nil {
		obj = map[string]any{}
	}
	obj["peer_id"] = mat.PeerID
	obj["slot"] = mat.Slot
	obj["addr_p_sp"] = mat.AddrPSP
	obj["addr_s_sp"] = mat.AddrSSP
	obj["addr_p_ps"] = mat.AddrPPS
	obj["addr_s_ps"] = mat.AddrSPS
	obj["iface_sp"] = mat.IfaceSP
	obj["iface_ps"] = mat.IfacePS
	obj["port_sp"] = mat.PortSP
	obj["port_ps"] = mat.PortPS
	obj["wss_sp"] = mat.WSSSP
	obj["wss_ps"] = mat.WSSPS
	return json.MarshalIndent(obj, "", "  ")
}

// validatePeerMaterialForSCP fills slot-0 defaults and refuses incomplete or wrong ports/addrs.
func validatePeerMaterialForSCP(mat *peerMaterialSCP, peerID string) error {
	if mat.PeerID != peerID {
		return fmt.Errorf("peer material identity: PeerID %q != expected %q — refuse SCP/bootstrap", mat.PeerID, peerID)
	}
	if mat.Slot < 0 || mat.Slot > 3 {
		return fmt.Errorf("peer material slot %d out of range", mat.Slot)
	}
	slot := svcpaths.SlotTable()[mat.Slot]
	if mat.Slot == 0 {
		if mat.IfaceSP == "" {
			mat.IfaceSP = slot.IfaceSP
		}
		if mat.IfacePS == "" {
			mat.IfacePS = slot.IfacePS
		}
		if mat.AddrPSP == "" {
			mat.AddrPSP = slot.AddrP_SP
		}
		if mat.AddrPPS == "" {
			mat.AddrPPS = slot.AddrP_PS
		}
		if mat.AddrSSP == "" {
			mat.AddrSSP = slot.AddrS_SP
		}
		if mat.AddrSPS == "" {
			mat.AddrSPS = slot.AddrS_PS
		}
		if mat.PortSP == 0 {
			mat.PortSP = slot.PortSP
		}
		if mat.PortPS == 0 {
			mat.PortPS = slot.PortPS
		}
		if mat.WSSSP == 0 {
			mat.WSSSP = slot.WSS_SP
		}
		if mat.WSSPS == 0 {
			mat.WSSPS = slot.WSS_PS
		}
	} else {
		if mat.IfaceSP == "" || mat.IfacePS == "" || mat.AddrPSP == "" || mat.AddrPPS == "" || mat.AddrSSP == "" || mat.AddrSPS == "" ||
			mat.PortSP == 0 || mat.PortPS == 0 || mat.WSSSP == 0 || mat.WSSPS == 0 {
			return fmt.Errorf("peer material slot %d incomplete (iface/addr/port/wss required) — refuse SCP", mat.Slot)
		}
	}
	if mat.PortSP != slot.PortSP || mat.PortPS != slot.PortPS || mat.WSSSP != slot.WSS_SP || mat.WSSPS != slot.WSS_PS {
		return fmt.Errorf("peer material slot %d ports/wss mismatch table (got port_sp=%d port_ps=%d wss_sp=%d wss_ps=%d want %d/%d/%d/%d) — refuse SCP",
			mat.Slot, mat.PortSP, mat.PortPS, mat.WSSSP, mat.WSSPS, slot.PortSP, slot.PortPS, slot.WSS_SP, slot.WSS_PS)
	}
	if mat.IfaceSP != slot.IfaceSP || mat.IfacePS != slot.IfacePS ||
		mat.AddrPSP != slot.AddrP_SP || mat.AddrSSP != slot.AddrS_SP || mat.AddrPPS != slot.AddrP_PS || mat.AddrSPS != slot.AddrS_PS {
		return fmt.Errorf("peer material slot %d iface/addr mismatch SlotTable — refuse SCP", mat.Slot)
	}
	return nil
}

type secondaryPack struct {
	SchemaVersion   int             `json:"schema_version"`
	MinAgentVersion string          `json:"min_agent_version"`
	Bundle          json.RawMessage `json:"bundle"`
	AgentID         string          `json:"agent_id"`
	AgentToken      string          `json:"agent_token"`
	CoreURL         string          `json:"core_url"`
	MTLSCAB64       string          `json:"mtls_ca_b64"`
	MTLSCertB64     string          `json:"mtls_cert_b64"`
	MTLSKeyB64      string          `json:"mtls_key_b64"`
	SNI             string          `json:"sni"`
}

// extractJSONObject returns the first complete top-level JSON object from mixed stdout.
// R12: no legacy "from { to EOF" fallback — decode must succeed.
func extractJSONObject(s string) (string, error) {
	i := strings.Index(s, "{")
	if i < 0 {
		return "", fmt.Errorf("no JSON object in output")
	}
	s = s[i:]
	dec := json.NewDecoder(bytes.NewReader([]byte(s)))
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return "", fmt.Errorf("JSON decode: %w", err)
	}
	return string(raw), nil
}

// materialVerifyRemoteCmd is the remote script for full material compare on B.
// Expected JSON is supplied only via SSH stdin (never argv, never a file on B).
func materialVerifyRemoteCmd() string {
	return `set -e
f=/etc/netductor/svc-paths/material.json
test -f "$f"
if ! command -v python3 >/dev/null 2>&1; then
  echo "python3 required for material verify — refuse skip-SCP" >&2
  exit 2
fi
python3 -c '
import json,sys,os,stat
fd=os.open(sys.argv[1], os.O_RDONLY | getattr(os,"O_NOFOLLOW",0) | getattr(os,"O_CLOEXEC",0))
try:
    st=os.fstat(fd)
    if not stat.S_ISREG(st.st_mode):
        raise SystemExit("installed material is not a regular file")
    if st.st_uid != os.geteuid() or (st.st_mode & 0o077):
        raise SystemExit("installed material ownership or permissions are unsafe")
    if st.st_size < 0 or st.st_size > 1048576:
        raise SystemExit("installed material size is invalid")
    with os.fdopen(fd, "r") as f:
        fd=-1
        a=json.load(f)
finally:
    if fd >= 0:
        os.close(fd)
b=json.load(sys.stdin)
req=["peer_id","slot","sp_pub_p","ps_pub_p","sp_priv_s","ps_priv_s","sp_pub_s","ps_pub_s",
     "addr_p_sp","addr_s_sp","addr_p_ps","addr_s_ps","port_sp","port_ps","wss_sp","wss_ps","iface_sp","iface_ps"]
missing_e=[k for k in req if k not in b]
missing_i=[k for k in req if k not in a]
if missing_e:
    raise SystemExit("expected material missing fields: "+",".join(missing_e))
if missing_i:
    raise SystemExit("installed material missing fields: "+",".join(missing_i))
# Strict JSON equality (sort_keys + type-preserving dumps avoids True==1 pitfalls on diagnostics).
sa=json.dumps(a, sort_keys=True, separators=(",",":"))
sb=json.dumps(b, sort_keys=True, separators=(",",":"))
if sa!=sb:
    def walk(x,y,p):
        if type(x) is not type(y):
            yield p or "$"
            return
        if isinstance(x, dict):
            for k in sorted(set(x)|set(y)):
                np=(p+"." if p else "")+str(k)
                if k not in x:
                    yield np+"(extra)"; continue
                if k not in y:
                    yield np+"(missing)"; continue
                yield from walk(x[k],y[k],np)
            return
        if isinstance(x, list):
            if len(x)!=len(y):
                yield (p or "$")+"(len)"; return
            for i,(xi,yi) in enumerate(zip(x,y)):
                yield from walk(xi,yi,(p or "$")+"["+str(i)+"]")
            return
        if x!=y:
            yield p or "$"
    diffs=list(walk(a,b,""))
    raise SystemExit("mismatch fields: "+",".join(diffs) if diffs else "canonical")
print("material full match")
' "$f"
`
}

// printRemoteAllowlist never echoes remote stdout (untrusted). Success paths only log a fixed stage status.
// out/prefixes kept for call-site clarity; they are not printed.
func printRemoteAllowlist(stage string, out string, prefixes ...string) {
	_ = out
	_ = prefixes
	fmt.Fprintln(os.Stderr, stage+": ok")
}

// printVPNHostnameStatus reports whether a shared hostname is configured - never echoes remote body or raw value.
func printVPNHostnameStatus(out string) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "vpn_hostname=") {
			h := strings.TrimSpace(strings.TrimPrefix(line, "vpn_hostname="))
			if h != "" && len(h) < 256 {
				fmt.Fprintln(os.Stderr, "vpn-hostname: configured")
				return
			}
		}
		if strings.HasPrefix(line, "NOTE:") {
			fmt.Fprintln(os.Stderr, "vpn-hostname: none")
			return
		}
	}
	fmt.Fprintln(os.Stderr, "vpn-hostname: ok")
}

// validateSecondaryPeerPreflight rejects registry conflicts and slot exhaustion
// before the operator performs irreversible SSH hardening on a new host.

// printMigrationBaseline dumps current active/preferred peers before a new deploy.
// Operator must know which peer stays live (A) while B is provisioned.
func printMigrationBaseline(idx *svcpaths.PeersIndex, newPeerID, newIP string) {
	if idx == nil {
		return
	}
	fmt.Fprintln(os.Stderr, "==> migration baseline (active egress must stay up; deploy never promotes)")
	active := idx.Find(idx.ActiveID)
	if active != nil && active.State != "removed" {
		fmt.Fprintf(os.Stderr, "    active_id=%s state=%s slot=%d ip=%s\n", active.ID, active.State, active.Slot.Index, active.PublicIP)
	} else if strings.TrimSpace(idx.ActiveID) != "" {
		fmt.Fprintf(os.Stderr, "    active_id=%s (not in registry or removed)\n", idx.ActiveID)
	} else {
		fmt.Fprintln(os.Stderr, "    active_id=(none) — first secondary or registry empty")
	}
	for _, p := range idx.Peers {
		if p.State == "removed" {
			continue
		}
		mark := ""
		if p.ID == idx.ActiveID {
			mark = " [active]"
		}
		fmt.Fprintf(os.Stderr, "    peer %-28s state=%-10s slot=%d ip=%s%s\n", p.ID, p.State, p.Slot.Index, p.PublicIP, mark)
	}
	fmt.Fprintf(os.Stderr, "    deploying peer_id=%s ip=%s (Promote=false enforced)\n", newPeerID, newIP)
}

// checkMigrationPeerConflict refuses deploys that would clobber the live active egress.
func checkMigrationPeerConflict(idx *svcpaths.PeersIndex, peerID, publicIP string) error {
	if idx == nil {
		return nil
	}
	peerID = strings.TrimSpace(peerID)
	publicIP = strings.TrimSpace(publicIP)
	active := idx.Find(idx.ActiveID)
	if active == nil || active.State == "removed" {
		return nil
	}
	// New peer id must not equal active id unless same public IP (resume same host).
	if peerID == active.ID {
		if publicIP != "" && publicIP != active.PublicIP {
			return fmt.Errorf("peer preflight: peer_id %q is the ACTIVE egress (ip=%s); cannot redeploy it as %s — pick a new peer id for the new VPS, promote later, then remove the old peer", peerID, active.PublicIP, publicIP)
		}
		// Same id+ip: journal resume / re-provision of current secondary — allowed.
		return nil
	}
	// New VPS must not steal the active public IP under a different peer id.
	if publicIP != "" && publicIP == active.PublicIP {
		return fmt.Errorf("peer preflight: public IP %s belongs to ACTIVE peer %q — deploy would collide with live egress; use a different VPS IP", publicIP, active.ID)
	}
	// Any non-removed peer already owns this IP under another id.
	for _, p := range idx.Peers {
		if p.State == "removed" {
			continue
		}
		if p.PublicIP == publicIP && p.ID != peerID {
			return fmt.Errorf("peer preflight: IP %s already belongs to peer %q (requested %q)", publicIP, p.ID, peerID)
		}
	}
	return nil
}

func validateSecondaryPeerPreflight(raw, peerID, publicIP string) error {
	jsonText, err := extractJSONObject(raw)
	if err != nil {
		return fmt.Errorf("peer preflight: decode registry output: %w", err)
	}
	var idx svcpaths.PeersIndex
	if err := json.Unmarshal([]byte(jsonText), &idx); err != nil {
		return fmt.Errorf("peer preflight: parse registry: %w", err)
	}
	if idx.Version != 0 && idx.Version != 1 {
		return fmt.Errorf("peer preflight: unsupported registry schema %d", idx.Version)
	}
	printMigrationBaseline(&idx, peerID, publicIP)
	if err := checkMigrationPeerConflict(&idx, peerID, publicIP); err != nil {
		return err
	}
	slots := svcpaths.SlotTable()
	used := make(map[int]bool)
	activeIDs := make(map[string]string)
	activeIPs := make(map[string]string)
	matched := false
	for _, p := range idx.Peers {
		if p.ID == peerID && p.State == "removed" {
			return fmt.Errorf("peer preflight: id %q is removed; use a new peer ID or recover/remove its tombstone before provision", peerID)
		}
		if p.State == "removed" {
			continue
		}
		if priorIP, exists := activeIDs[p.ID]; exists {
			return fmt.Errorf("peer preflight: duplicate active peer ID %q for IPs %s and %s", p.ID, priorIP, p.PublicIP)
		}
		if priorID, exists := activeIPs[p.PublicIP]; exists {
			return fmt.Errorf("peer preflight: duplicate active public IP %s for peers %q and %q", p.PublicIP, priorID, p.ID)
		}
		activeIDs[p.ID] = p.PublicIP
		activeIPs[p.PublicIP] = p.ID
		if p.Slot.Index < 0 || p.Slot.Index >= len(slots) || p.Slot != slots[p.Slot.Index] {
			return fmt.Errorf("peer preflight: registry peer %q has invalid slot tuple (slot=%d)", p.ID, p.Slot.Index)
		}
		if used[p.Slot.Index] {
			return fmt.Errorf("peer preflight: registry has duplicate active slot %d", p.Slot.Index)
		}
		used[p.Slot.Index] = true
		if p.ID == peerID {
			if p.PublicIP != publicIP {
				return fmt.Errorf("peer preflight: id %q already belongs to IP %s (requested %s)", peerID, p.PublicIP, publicIP)
			}
			if p.Slot.Index < 0 || p.Slot.Index >= len(slots) || p.Slot != slots[p.Slot.Index] {
				return fmt.Errorf("peer preflight: registered peer %q has invalid slot material (slot=%d)", peerID, p.Slot.Index)
			}
			matched = true
		}
		if p.PublicIP == publicIP && p.ID != peerID {
			return fmt.Errorf("peer preflight: IP %s already belongs to peer %q (requested %q)", publicIP, p.ID, peerID)
		}
	}
	if matched {
		return nil
	}
	for _, slot := range slots {
		if !used[slot.Index] {
			return nil
		}
	}
	return fmt.Errorf("peer preflight: no free service-plane slots (max %d); new Secondary was not provisioned", len(slots))
}

// validateDeployPeerID validates the identifier before it is interpolated
// into remote shell commands or regular expressions.
func validateDeployPeerID(id string) error {
	if len(id) == 0 || len(id) > 64 {
		return fmt.Errorf("peer ID must contain 1..64 ASCII characters")
	}
	isAlphaNum := func(ch byte) bool {
		return ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9'
	}
	if !isAlphaNum(id[0]) {
		return fmt.Errorf("invalid peer ID %q: first character must be alphanumeric", id)
	}
	for i := 1; i < len(id); i++ {
		if !isAlphaNum(id[i]) && id[i] != '_' && id[i] != '-' {
			return fmt.Errorf("invalid peer ID %q: use only ASCII letters, digits, underscore, and hyphen", id)
		}
	}
	return nil
}

func secondaryPackName(host string) string {
	return "secondary-" + strings.ReplaceAll(strings.TrimSpace(host), ".", "-")
}

func DeploySecondary(o SecondaryOpts) error {
	if o.Promote {
		return fmt.Errorf("deploy does not promote: run client traffic test on B, then svc-paths peer ready/promote")
	}
	if o.SecondaryHost == "" {
		return fmt.Errorf("secondary host required")
	}
	return withHostDeployLock(o.SecondaryHost, func() error {
		return deploySecondaryBody(o)
	})
}

func deploySecondaryBody(o SecondaryOpts) error {
	if o.PrimaryHost == "" || o.PrimaryKey == "" {
		return fmt.Errorf("primary host and SSH key required")
	}
	if o.SecondaryHost == "" {
		return fmt.Errorf("secondary host required")
	}
	// Service-plane peer-ip requires a public IPv4 (not hostname). Fail before SSH harden.
	if errIP := requirePublicIPv4Role("primary host", o.PrimaryHost); errIP != nil {
		return errIP
	}
	if errIP := requirePublicIPv4(o.SecondaryHost); errIP != nil {
		return errIP
	}
	mode, provPort, secKey, errMode := ResolveSecondarySSH(o)
	if errMode != nil {
		return errMode
	}
	o.SSHMode = mode
	if mode == SSHModeResume {
		o.SecondaryPass = "" // key-only; do not offer password
		o.SecondarySSHKey = secKey
	} else {
		o.SecondarySSHKey = "" // initial installs primary pubkey, not a separate key
	}
	if o.PrimaryUser == "" {
		o.PrimaryUser = "root"
	}
	if o.SecondaryUser == "" {
		o.SecondaryUser = "root"
	}
	if o.SNI == "" {
		o.SNI = ndconfig.DefaultSNI()
	}
	o.PrimaryKey = expandUserPath(o.PrimaryKey)
	o.SecondarySSHKey = expandUserPath(o.SecondarySSHKey)
	pub := strings.TrimSpace(o.OperatorPubKey)
	if pub == "" {
		pubPath := o.PrimaryKey + ".pub"
		b, err := os.ReadFile(pubPath)
		if err != nil {
			return fmt.Errorf("read operator pubkey %s: %w", pubPath, err)
		}
		pub = strings.TrimSpace(string(b))
	} else if !strings.HasPrefix(pub, "ssh-") {
		pubPath := expandUserPath(pub)
		b, err := os.ReadFile(pubPath)
		if err != nil {
			return fmt.Errorf("read operator pubkey %s: %w", pubPath, err)
		}
		pub = strings.TrimSpace(string(b))
	}
	if pub == "" {
		return fmt.Errorf("operator pubkey empty")
	}

	fmt.Fprintln(os.Stderr, "==> secondary deploy: Mac-direct (primary prepares pack; Mac SSHs to secondary)")
	pPort, errP := primarySSHPort(o)
	if errP != nil {
		return errP
	}
	prev, errState := loadDeployState(o.SecondaryHost)
	if errState != nil {
		return fmt.Errorf("deploy journal: %w", errState)
	}
	if prev != nil && effectiveStage(prev) != "" {
		fmt.Fprintf(os.Stderr, "==> resume deploy host=%s last_ok=%s status=%s peer=%s agent=%s\n",
			o.SecondaryHost, effectiveStage(prev), prev.Status, prev.PeerID, prev.AgentID)
	}

	peerIDEarly := strings.TrimSpace(o.PeerID)
	if peerIDEarly == "" {
		peerIDEarly = "peer-" + strings.ReplaceAll(o.SecondaryHost, ".", "-")
	}
	if prev != nil && prev.PeerID != "" {
		if strings.TrimSpace(o.PeerID) != "" && prev.PeerID != peerIDEarly {
			return fmt.Errorf("deploy journal peer_id %q != requested %q — refuse auto-switch", prev.PeerID, peerIDEarly)
		}
		peerIDEarly = prev.PeerID
	}
	if err := validateDeployPeerID(peerIDEarly); err != nil {
		return fmt.Errorf("deploy peer identity: %w", err)
	}
	var pack secondaryPack
	var out string
	var err error
	var raw string
	var errJ error

	// If provisioning completed but the local success checkpoint was lost,
	// AgentID + the in-progress marker let us prove the hardened endpoint instead
	// of blindly running the password/bootstrap path a second time.
	uncertainProvision := canRecoverProvision(prev)
	// Older journals may contain provision_started + AgentID even though AgentID
	// was persisted before ProvisionFromCore. That state does not prove that
	// provisioning completed; fail closed instead of probing :52222 or blindly
	// repeating password bootstrap. Inspect the host before an explicit resume.
	if prev != nil && prev.CurrentStep == StageProvisionStarted && prev.AgentID != "" {
		return failDeploy(&prev, peerIDEarly, prev.AgentID, o.SecondaryHost, fmt.Errorf(
			"provision outcome is ambiguous (journal current_step=%s, agent=%s): this checkpoint predates the explicit completion marker; refusing automatic recovery or reprovision — inspect SSH :22 and :52222 on the Secondary before choosing resume",
			prev.CurrentStep, prev.AgentID))
	}
	// Advanced journal: never auto-reprovision. SSH/resume problems fail closed.
	advanced := canSkipProvision(prev) && prev != nil && prev.AgentID != ""
	skipProv := false
	if uncertainProvision {
		fmt.Fprintln(os.Stderr, "==> provisioning checkpoint uncertain; verify finalized key-only SSH on :52222")
		secKeyP, secPassP := secondaryDialKey(o)
		verifyCmd := "set -e; systemctl is-active --quiet netductor-secondary-agent; systemctl is-active --quiet sing-box"
		if _, verifyErr := runSSHOnPort("52222", "", secKeyP, o.SecondaryUser, o.SecondaryHost, verifyCmd, secPassP); verifyErr != nil {
			return failDeploy(&prev, peerIDEarly, prev.AgentID, o.SecondaryHost, fmt.Errorf("provision outcome is uncertain (journal current_step=%s, agent=%s); key-only SSH/service verification on :52222 failed — refusing automatic reprovision: %w", prev.CurrentStep, prev.AgentID, verifyErr))
		}
		pack.AgentID = prev.AgentID
		if err := checkpointSuccess(&prev, peerIDEarly, pack.AgentID, o.SecondaryHost, StageProvisioned); err != nil {
			return err
		}
		skipProv = true
	}
	if advanced {
		if o.SSHMode != SSHModeResume {
			return fmt.Errorf("deploy journal last_ok=%s agent=%s — refuse full provision in initial SSH mode; use resume (key :52222) or deploy journal clear %s",
				effectiveStage(prev), prev.AgentID, o.SecondaryHost)
		}
		fmt.Fprintln(os.Stderr, "==> skip prepare-pack+provision (journal stage>=provisioned, resume SSH)")
		pack.AgentID = prev.AgentID
		const day2PortProbe = "52222"
		secKeyP, secPassP := secondaryDialKey(o)
		if _, errP := runSSHOnPort(day2PortProbe, "", secKeyP, o.SecondaryUser, o.SecondaryHost, "true", secPassP); errP != nil {
			return failDeploy(&prev, peerIDEarly, prev.AgentID, o.SecondaryHost, fmt.Errorf("resume SSH %s:52222 failed (journal last_ok=%s) — refuse automatic re-provision: %w",
				o.SecondaryHost, effectiveStage(prev), errP))
		}
		skipProv = true
	}

	if !skipProv {
		if err := markCurrentStep(&prev, peerIDEarly, "", o.SecondaryHost, StageProvisionStarted); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "==> 1/2 primary prepare-pack on", o.PrimaryHost, "port", pPort)
		switch st, errPin := secondary.CheckTOFUPin(o.PrimaryHost, pPort); {
		case errPin != nil:
			return failDeploy(&prev, peerIDEarly, "", o.SecondaryHost, fmt.Errorf("prepare-pack: primary host-key store: %w", errPin))
		case st == secondary.PinLost:
			return failDeploy(&prev, peerIDEarly, "", o.SecondaryHost, fmt.Errorf(
				"prepare-pack: hostkey_pin_lost for primary %s:%s — pin was known but missing; recovery: netductor-op ssh-trust after documented forget, not auto-accept",
				o.PrimaryHost, pPort))
		case st == secondary.PinAbsent:
			return failDeploy(&prev, peerIDEarly, "", o.SecondaryHost, fmt.Errorf(
				"prepare-pack: hostkey_pin_missing for primary %s:%s — trust first: netductor-op ssh-trust %s --port %s --show then --fingerprint SHA256:… (VPS console)",
				o.PrimaryHost, pPort, o.PrimaryHost, pPort))
		}

		// Check Primary registry/slot capacity before preparing credentials or
		// touching the new host. This avoids hardening a host that cannot be
		// attached to the service plane.
		peerPreflight, errPreflight := runSSHOnPort(pPort, "", o.PrimaryKey, o.PrimaryUser, o.PrimaryHost,
			"netductor svc-paths peer list", o.PrimaryKeyPassphrase)
		if errPreflight != nil {
			return failDeploy(&prev, peerIDEarly, "", o.SecondaryHost, safeStageErr("peer-preflight", "ssh", errPreflight))
		}
		if err := validateSecondaryPeerPreflight(peerPreflight, peerIDEarly, o.SecondaryHost); err != nil {
			return failDeploy(&prev, peerIDEarly, "", o.SecondaryHost, err)
		}
		prep := "netductor secondary prepare-pack --name " + ShellQuote(secondaryPackName(o.SecondaryHost)) + " --sni " + ShellQuote(o.SNI)
		out, err = runSSHOnPort(pPort, "", o.PrimaryKey, o.PrimaryUser, o.PrimaryHost, prep, o.PrimaryKeyPassphrase)
		if err != nil {
			return failDeploy(&prev, peerIDEarly, "", o.SecondaryHost, safeStageErrOut("prepare-pack", "ssh", err, out))
		}
		raw, errJ = extractJSONObject(out)
		if errJ != nil {
			return failDeploy(&prev, peerIDEarly, "", o.SecondaryHost, safeStageErr("prepare-pack", "extract_json", errJ))
		}
		if err := json.Unmarshal([]byte(raw), &pack); err != nil {
			return failDeploy(&prev, peerIDEarly, "", o.SecondaryHost, safeStageErr("prepare-pack", "parse_json", err))
		}
		if pack.AgentID == "" || pack.AgentToken == "" || len(pack.Bundle) == 0 {
			return failDeploy(&prev, peerIDEarly, "", o.SecondaryHost, safeStageErr("prepare-pack", "missing_fields", nil))
		}
		const packSchema = 1
		if pack.SchemaVersion != packSchema {
			return failDeploy(&prev, peerIDEarly, pack.AgentID, o.SecondaryHost, fmt.Errorf("prepare-pack schema_version %d unsupported (need %d; missing/0 rejected)", pack.SchemaVersion, packSchema))
		}
		if pack.MinAgentVersion != "" {
			if !version.ValidDotVersion(pack.MinAgentVersion) {
				return failDeploy(&prev, peerIDEarly, pack.AgentID, o.SecondaryHost, fmt.Errorf("prepare-pack min_agent_version %q invalid", pack.MinAgentVersion))
			}
			if version.Less(version.Release, pack.MinAgentVersion) {
				return failDeploy(&prev, peerIDEarly, pack.AgentID, o.SecondaryHost, fmt.Errorf("operator binary %s older than pack min_agent_version %s — upgrade before provision", version.Release, pack.MinAgentVersion))
			}
		}
		ca, err := base64.StdEncoding.DecodeString(pack.MTLSCAB64)
		if err != nil {
			return failDeploy(&prev, peerIDEarly, pack.AgentID, o.SecondaryHost, safeStageErr("prepare-pack", "mtls_ca", err))
		}
		cert, err := base64.StdEncoding.DecodeString(pack.MTLSCertB64)
		if err != nil {
			return failDeploy(&prev, peerIDEarly, pack.AgentID, o.SecondaryHost, safeStageErr("prepare-pack", "mtls_cert", err))
		}
		key, err := base64.StdEncoding.DecodeString(pack.MTLSKeyB64)
		if err != nil {
			return failDeploy(&prev, peerIDEarly, pack.AgentID, o.SecondaryHost, safeStageErr("prepare-pack", "mtls_key", err))
		}

		// Persist the pack's stable agent identity before touching the Secondary.
		// If provisioning succeeds but its completion checkpoint cannot be written,
		// the next run can verify :52222 and recover without re-provisioning.
		if err := markCurrentStep(&prev, peerIDEarly, pack.AgentID, o.SecondaryHost, StageProvisionStarted); err != nil {
			return err
		}
		if o.SSHMode == SSHModeResume {
			fmt.Fprintln(os.Stderr, "==> 2/2 Mac → secondary", o.SecondaryHost, "(resume, key-only :52222)")
		} else {
			fmt.Fprintln(os.Stderr, "==> 2/2 Mac → secondary", o.SecondaryHost, "(initial, password once, then key-only)")
		}
		// R6/R16: host-key mismatch must NOT auto-forget or retry with password (MITM risk).
		// Explicit ForceReinstall only after operator verified fingerprint offline.
		// Always pass operator private key for post-bootstrap key-only verify (PrimaryKey when SecondarySSHKey empty).
		opKey := strings.TrimSpace(o.SecondarySSHKey)
		if opKey == "" {
			opKey = strings.TrimSpace(o.PrimaryKey)
		}
		res, err := secondary.ProvisionFromCore(secondary.ProvisionIn{
			Host: o.SecondaryHost, Port: provPort, User: o.SecondaryUser,
			Password: o.SecondaryPass, SSHPrivateKey: opKey,
			SSHKeyPassphrase: secondaryKeyPass(o),
			SNI:              o.SNI, OperatorPubKey: pub,
			MTLSCA: ca, MTLSCert: cert, MTLSKey: key,
			ForceReinstall: o.ForceReinstall,
		}, string(pack.Bundle))
		if err != nil && isSSHHostKeyError(err) {
			return failDeploy(&prev, peerIDEarly, pack.AgentID, o.SecondaryHost, fmt.Errorf(
				"SSH host key mismatch for %s — refuse auto-trust.\n"+
					"Verify fingerprint offline, then:\n"+
					"  netductor ssh-hosts forget --kind relay %s\n"+
					"  ssh-keygen -R %s; ssh-keygen -R '[%s]:22'; ssh-keygen -R '[%s]:52222'\n"+
					"Re-run deploy (or set ForceReinstall after forget).",
				o.SecondaryHost, o.SecondaryHost, o.SecondaryHost, o.SecondaryHost, o.SecondaryHost))
		}
		if err != nil {
			// Redacted tail only: raw join logs can contain tokens.
			log := ""
			if res != nil {
				log = res.Log
			}
			return failDeploy(&prev, peerIDEarly, pack.AgentID, o.SecondaryHost, safeStageErrOut("secondary-provision", "ssh", err, log))
		}
		if res == nil || !res.AgentOK || !res.SingBoxOK {
			return failDeploy(&prev, peerIDEarly, pack.AgentID, o.SecondaryHost, safeStageErr("secondary-provision", "health", fmt.Errorf("not healthy")))
		}
		// This marker is written only after ProvisionFromCore returned success:
		// SSH hardening is finalized, rollback cancelled, and key-only :52222
		// independently verified. Only this state may use uncertain-success recovery.
		if err := markCurrentStep(&prev, peerIDEarly, pack.AgentID, o.SecondaryHost, CurrentStepProvisionFinalized); err != nil {
			return err
		}
		// Success only: allowlisted local status lines (no remote dump).
		if res != nil {
			for _, line := range strings.Split(res.Log, "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				ok := strings.HasPrefix(line, "ssh connected") ||
					strings.HasPrefix(line, "operator pubkey") ||
					strings.HasPrefix(line, "mtls client") ||
					strings.HasPrefix(line, "remote join") ||
					strings.HasPrefix(line, "password auth") ||
					strings.HasPrefix(line, "join ok")
				if ok {
					fmt.Fprintln(os.Stderr, line)
				}
			}
		}
	} // end !skipProv

	// ProvisionFromCore returns only after SSH hardening is finalized, rollback
	// is cancelled, and the independent post-finalize key-only check passed.
	// Persist that recovery boundary before later verification/sync can fail:
	// retries must resume on :52222, never attempt password-based reprovision.
	if err := checkpointSuccess(&prev, peerIDEarly, pack.AgentID, o.SecondaryHost, StageProvisioned); err != nil {
		return err
	}

	const day2Port = "52222"
	fmt.Fprintln(os.Stderr, "==> verify SSH key-only on", o.SecondaryHost+":"+day2Port)
	secKey, secPass := secondaryDialKey(o)
	if _, err := runSSHOnPort(day2Port, "", secKey, o.SecondaryUser, o.SecondaryHost, "true", secPass); err != nil {
		return failDeploy(&prev, peerIDEarly, pack.AgentID, o.SecondaryHost, fmt.Errorf("post-harden SSH %s:%s failed (key-only): %w", o.SecondaryHost, day2Port, err))
	}

	fmt.Fprintln(os.Stderr, "==> primary: secondary sync + fleet status")
	out, err = runSSHOnPort(pPort, "", o.PrimaryKey, o.PrimaryUser, o.PrimaryHost,
		"netductor secondary sync && netductor fleet status",
		o.PrimaryKeyPassphrase)
	if err != nil {
		return failDeploy(&prev, peerIDEarly, pack.AgentID, o.SecondaryHost, safeStageErr("secondary-sync", "ssh", err))
	}
	printRemoteAllowlist("secondary-sync", out, "secondary", "fleet", "config_ver")

	if path, err := CollectOperatorSecrets("secondary", o.SecondaryUser, o.SecondaryHost, secKey, secPass); err != nil {
		fmt.Fprintln(os.Stderr, "warn: credentials collect:", err)
	} else {
		fmt.Fprintln(os.Stderr, "  Credentials file:", path)
	}

	fmt.Fprintln(os.Stderr, "==> 3/3 svc-paths peer add + bootstrap (Blue-Green slot)")
	primIP, secIP := o.PrimaryHost, o.SecondaryHost
	peerID := peerIDEarly
	if canSkipPeerAdd(prev) {
		fmt.Fprintln(os.Stderr, "==> peer add resume: expect existing material (idempotent PeerAdd, no new keys)")
	}
	if err := markCurrentStep(&prev, peerID, pack.AgentID, o.SecondaryHost, StagePeerAddStarted); err != nil {
		return err
	}
	pre := fmt.Sprintf(
		"set -e; mkdir -p /etc/netductor/secrets; printf '%%s\n' %s > /etc/netductor/secrets/public_ip; netductor svc-paths peer add --peer-ip %s --id %s --primary-ip %s",
		ShellQuote(primIP), ShellQuote(secIP), ShellQuote(peerID), ShellQuote(primIP),
	)
	out, err = runSSHOnPort(pPort, "", o.PrimaryKey, o.PrimaryUser, o.PrimaryHost, pre, o.PrimaryKeyPassphrase)
	if err != nil && (strings.Contains(out, "peer recover") || (err != nil && strings.Contains(err.Error(), "peer recover"))) {
		fmt.Fprintln(os.Stderr, "==> incomplete peer add — recovering", peerID)
		rec := "netductor svc-paths peer recover " + ShellQuote(peerID)
		outR, errR := runSSHOnPort(pPort, "", o.PrimaryKey, o.PrimaryUser, o.PrimaryHost, rec, o.PrimaryKeyPassphrase)
		if errR != nil {
			return failDeploy(&prev, peerID, pack.AgentID, o.SecondaryHost, safeStageErrOut("peer-recover", "ssh", errR, outR))
		}
		printRemoteAllowlist("peer-recover", outR, "svc-paths", "peer", "recovered")
		out, err = runSSHOnPort(pPort, "", o.PrimaryKey, o.PrimaryUser, o.PrimaryHost, pre, o.PrimaryKeyPassphrase)
	}
	if err != nil {
		return failDeploy(&prev, peerID, pack.AgentID, o.SecondaryHost, safeStageErrOut("peer-add", "ssh", err, out))
	}
	raw, errJ = extractJSONObject(out)
	if errJ != nil {
		return failDeploy(&prev, peerID, pack.AgentID, o.SecondaryHost, safeStageErr("peer-add", "extract_json", errJ))
	}
	var mat peerMaterialSCP
	if err := json.Unmarshal([]byte(raw), &mat); err != nil {
		return failDeploy(&prev, peerID, pack.AgentID, o.SecondaryHost, safeStageErr("peer-add", "decode", err))
	}
	if err := validatePeerMaterialForSCP(&mat, peerID); err != nil {
		return failDeploy(&prev, peerID, pack.AgentID, o.SecondaryHost, err)
	}
	if err := checkpointSuccess(&prev, peerID, pack.AgentID, o.SecondaryHost, StagePeerPrepared); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "  peer slot=%d ifaces=%s/%s primary_sp=%s wss_sp=%d port_sp=%d\n", mat.Slot, mat.IfaceSP, mat.IfacePS, mat.AddrPSP, mat.WSSSP, mat.PortSP)

	// Ship material stays in operator memory; applied on B via SSH stdin (no remote /tmp secret file).
	ship, errShip := materialJSONForSCP(raw, mat)
	if errShip != nil {
		return failDeploy(&prev, peerID, pack.AgentID, o.SecondaryHost, safeStageErr("material", "normalize", errShip))
	}
	sum := sha256.Sum256(ship)
	shipSHA := hex.EncodeToString(sum[:])

	skipSCP := canSkipMaterialXfer(prev) && prev != nil && prev.MaterialSHA != "" && prev.MaterialSHA == shipSHA
	if skipSCP {
		// Expected material only on SSH stdin (not argv, not /tmp). Field names only on mismatch.
		verifyMat := materialVerifyRemoteCmd()
		outV, errV := runSSHOnPortWithStdin(day2Port, "", secKey, o.SecondaryUser, o.SecondaryHost, verifyMat, secPass, ship)
		if errV != nil {
			_ = outV // never echo remote verification stdout (secrets hygiene)
			fmt.Fprintln(os.Stderr, "warn: material verification failed — re-apply via bootstrap stdin")
			skipSCP = false
			if prev != nil {
				prev.BootstrappedMaterialSHA = ""
			}
		} else {
			printRemoteAllowlist("material-verify", outV, "material full match")
			fmt.Fprintln(os.Stderr, "==> skip SCP (full material match + journal SHA)")
		}
	}
	if !skipSCP {
		fmt.Fprintln(os.Stderr, "==> material will apply via bootstrap-secondary stdin (no remote temp file)")
	}
	if err := checkpointSuccessWithSHA(&prev, peerID, pack.AgentID, o.SecondaryHost, StageMaterialPrepared, shipSHA); err != nil {
		return err
	}

	// Slot-aware verification on B (not hardcoded slot 0).
	secVerify := fmt.Sprintf(`set -e
install -d -m 700 /etc/netductor/secrets
printf '%%s\n' %s > /etc/netductor/secrets/public_ip
chmod 600 /etc/netductor/secrets/public_ip
test "$(tr -d '\n' </etc/netductor/secrets/public_ip)" = %s
test -f /etc/netductor/secrets/secondary_core_url
grep -q %s /etc/netductor/secrets/secondary_core_url
test -f /etc/netductor/svc-paths/material.json
grep -q '"peer_id"[[:space:]]*:[[:space:]]*"%s"' /etc/netductor/svc-paths/material.json
grep -q '"slot"[[:space:]]*:[[:space:]]*%d' /etc/netductor/svc-paths/material.json
for u in nd-wss-sp-client nd-wss-ps-server wg-quick@%s wg-quick@%s; do
  st=$(systemctl is-active "$u" 2>/dev/null || true)
  test "$st" = active
done
ping -c1 -W3 %s >/dev/null
ping -c1 -W3 %s >/dev/null
echo "svc-paths secondary verify ok slot_iface=%s/%s"
`, ShellQuote(o.SecondaryHost), ShellQuote(o.SecondaryHost), ShellQuote(mat.AddrPSP), peerID, mat.Slot, ShellQuote(mat.IfaceSP), ShellQuote(mat.IfacePS),
		ShellQuote(mat.AddrPSP), ShellQuote(mat.AddrPPS), ShellQuote(mat.IfaceSP), ShellQuote(mat.IfacePS))
	secBoot := fmt.Sprintf(`set -e
install -d -m 700 /etc/netductor/secrets
printf '%%s\n' %s > /etc/netductor/secrets/public_ip
chmod 600 /etc/netductor/secrets/public_ip
netductor svc-paths bootstrap-secondary --material -
test "$(tr -d '\n' </etc/netductor/secrets/public_ip)" = %s
test -f /etc/netductor/secrets/secondary_core_url
grep -q %s /etc/netductor/secrets/secondary_core_url
for u in nd-wss-sp-client nd-wss-ps-server wg-quick@%s wg-quick@%s; do
  st=$(systemctl is-active "$u" 2>/dev/null || true)
  test "$st" = active
done
ping -c1 -W3 %s >/dev/null
ping -c1 -W3 %s >/dev/null
echo "svc-paths secondary ok slot_iface=%s/%s"
`, ShellQuote(o.SecondaryHost), ShellQuote(o.SecondaryHost), ShellQuote(mat.AddrPSP), ShellQuote(mat.IfaceSP), ShellQuote(mat.IfacePS),
		ShellQuote(mat.AddrPSP), ShellQuote(mat.AddrPPS), ShellQuote(mat.IfaceSP), ShellQuote(mat.IfacePS))
	useStdinShip := true
	bootScript := secBoot
	if canSkipBootstrapForMaterial(prev, shipSHA) {
		fmt.Fprintln(os.Stderr, "==> skip bootstrap-secondary (journal+material SHA match) — verify only")
		bootScript = secVerify
		useStdinShip = false
	} else if canSkipBootstrapB(prev) {
		fmt.Fprintln(os.Stderr, "==> material changed or bootstrap not bound to ship SHA — full bootstrap via stdin")
	}

	var out2 string
	var err2 error
	alreadyApplied := false
	// Manual or previous bootstrap leaves material+units up while the Mac journal
	// is still at peer_prepared. Verify first so we do not re-ship stdin and die
	// on a transport error for work that is already done.
	if useStdinShip {
		outV, errV := runSSHOnPort(day2Port, "", secKey, o.SecondaryUser, o.SecondaryHost, secVerify, secPass)
		if errV == nil {
			fmt.Fprintln(os.Stderr, "==> bootstrap-secondary already applied — verify only")
			alreadyApplied = true
			out2, err2 = outV, nil
		}
	}
	if !alreadyApplied {
		if useStdinShip {
			out2, err2 = runSSHOnPortWithStdin(day2Port, "", secKey, o.SecondaryUser, o.SecondaryHost, bootScript, secPass, ship)
		} else {
			out2, err2 = runSSHOnPort(day2Port, "", secKey, o.SecondaryUser, o.SecondaryHost, bootScript, secPass)
		}
	}
	if err2 != nil {
		if o.SSHMode != SSHModeResume && day2Port == "52222" {
			var out2b string
			var err2b error
			if useStdinShip {
				out2b, err2b = runSSHOnPortWithStdin("22", "", secKey, o.SecondaryUser, o.SecondaryHost, bootScript, secPass, ship)
			} else {
				out2b, err2b = runSSHOnPort("22", "", secKey, o.SecondaryUser, o.SecondaryHost, bootScript, secPass)
			}
			if err2b != nil {
				return failDeploy(&prev, peerID, pack.AgentID, o.SecondaryHost, safeStageErrOut("bootstrap-secondary", "ssh", err2b, out2b))
			}
			out2 = out2b
		} else {
			return failDeploy(&prev, peerID, pack.AgentID, o.SecondaryHost, safeStageErrOut("bootstrap-secondary", "ssh", err2, out2))
		}
	}
	printRemoteAllowlist("bootstrap-secondary", out2, "svc-paths secondary", "join ok")
	if err := checkpointBootstrapOK(&prev, peerID, pack.AgentID, o.SecondaryHost, shipSHA); err != nil {
		return err
	}

	// Primary firewall for this peer: mTLS 8789 from both secondary WG IPs + WSS_SP.
	// Serialize every backend mutation with ApplyRole and peer WSS updates.
	allowNoUFW := os.Getenv("NETDUCTOR_ALLOW_NO_UFW")
	ufwPeer := fmt.Sprintf(`set -euo pipefail
ALLOW_NO_UFW=%s
mkdir -p /run/lock
test ! -L /run/lock/netductor-firewall.lock
exec 9>/run/lock/netductor-firewall.lock
if ! flock -w 30 9; then echo "primary peer firewall lock timeout" >&2; exit 1; fi
if command -v ufw >/dev/null 2>&1; then
  if ! ufw status 2>/dev/null | grep -qi 'Status: active'; then
    if [ "$ALLOW_NO_UFW" = "1" ]; then
      echo "ufw inactive - skip by explicit NETDUCTOR_ALLOW_NO_UFW override"
      exit 0
    fi
    echo "ufw is installed but inactive; refusing to mutate a different firewall backend" >&2
    exit 1
  fi
  ufw allow from %s to any port 8789 proto tcp comment nd-mtls-sp
  ufw allow from %s to any port 8789 proto tcp comment nd-mtls-ps
  ufw allow from %s to any port %d proto tcp comment nd-wss-sp-slot
  status=$(ufw status)
  need() {
    src="$1"; port="$2"
    echo "$status" | awk -v src="$src" -v port="$port/tcp" '
      /ALLOW[[:space:]]+IN/ {
        s=0; p=0
        for (i=1;i<=NF;i++) { if ($i==src) s=1; if ($i==port) p=1 }
        if (s && p) found=1
      }
      END { exit found?0:1 }'
  }
  need %s 8789
  need %s 8789
  need %s %d
  echo "ufw peer rules verified"
elif command -v iptables >/dev/null 2>&1; then
  chain=$(iptables -S INPUT | awk '$1=="-A" && $2=="INPUT" && $3=="-j" && ($4=="NETDUCTOR_A" || $4=="NETDUCTOR_B") {print $4}')
  test "$(printf '%%s\n' "$chain" | sed '/^$/d' | wc -l)" -eq 1
  ensure_rule() {
    if ! iptables -C "$chain" "$@"; then
      iptables -I "$chain" 3 "$@"
    fi
  }
  # Verify persistence support before the first firewall mutation. Otherwise
  # a missing helper would leave runtime-only allowances after a failed deploy.
  command -v netfilter-persistent >/dev/null 2>&1
  ensure_rule -p tcp -s %s --dport 8789 -j ACCEPT
  ensure_rule -p tcp -s %s --dport 8789 -j ACCEPT
  ensure_rule -p tcp -s %s --dport %d -j ACCEPT
  netfilter-persistent save
  iptables -C "$chain" -p tcp -s %s --dport 8789 -j ACCEPT
  iptables -C "$chain" -p tcp -s %s --dport 8789 -j ACCEPT
  iptables -C "$chain" -p tcp -s %s --dport %d -j ACCEPT
  echo "iptables peer rules verified"
else
  if [ "$ALLOW_NO_UFW" = "1" ]; then
    echo "no firewall binary - skip by explicit NETDUCTOR_ALLOW_NO_UFW override"
    exit 0
  fi
  echo "no supported firewall backend on primary" >&2
  exit 1
fi
`, ShellQuote(allowNoUFW), ShellQuote(mat.AddrSSP), ShellQuote(mat.AddrSPS), ShellQuote(secIP), mat.WSSSP,
		ShellQuote(mat.AddrSSP), ShellQuote(mat.AddrSPS), ShellQuote(secIP), mat.WSSSP,
		ShellQuote(mat.AddrSSP), ShellQuote(mat.AddrSPS), ShellQuote(secIP), mat.WSSSP,
		ShellQuote(mat.AddrSSP), ShellQuote(mat.AddrSPS), ShellQuote(secIP), mat.WSSSP)
	if outU, errU := runSSHOnPort(pPort, "", o.PrimaryKey, o.PrimaryUser, o.PrimaryHost, ufwPeer, o.PrimaryKeyPassphrase); errU != nil {
		return failDeploy(&prev, peerID, pack.AgentID, o.SecondaryHost, fmt.Errorf("svc-paths primary firewall for peer slot: %w", errU))
	} else {
		printRemoteAllowlist("ufw-peer", outU, "ufw", "UFW", "skip")
	}
	if err := checkpointSuccess(&prev, peerID, pack.AgentID, o.SecondaryHost, StageFirewallVerified); err != nil {
		return err
	}

	// Primary: units active + ping secondary WG endpoints (bidirectional with B's pings to primary).
	spUnit := "nd-wss-sp-server"
	if mat.IfaceSP != "nd-svc-sp" {
		spUnit = "nd-wss-sp-server-" + mat.IfaceSP
	}
	psUnit := "nd-wss-ps-client"
	if mat.IfacePS != "nd-svc-ps" {
		psUnit = "nd-wss-ps-client-" + mat.IfacePS
	}
	primCheck := fmt.Sprintf(`set -e
for u in %s %s wg-quick@%s wg-quick@%s; do
  st=$(systemctl is-active "$u" 2>/dev/null || true)
  test "$st" = active || { echo "unit $u=$st"; exit 1; }
done
ping -c1 -W3 %s >/dev/null
ping -c1 -W3 %s >/dev/null
echo "primary peer units+ping ok -> %s %s"
`, ShellQuote(spUnit), ShellQuote(psUnit), ShellQuote(mat.IfaceSP), ShellQuote(mat.IfacePS),
		ShellQuote(mat.AddrSSP), ShellQuote(mat.AddrSPS), ShellQuote(mat.AddrSSP), ShellQuote(mat.AddrSPS))
	if outP2, errP2 := runSSHOnPort(pPort, "", o.PrimaryKey, o.PrimaryUser, o.PrimaryHost, primCheck, o.PrimaryKeyPassphrase); errP2 != nil {
		return failDeploy(&prev, peerID, pack.AgentID, o.SecondaryHost, fmt.Errorf("svc-paths primary SP/PS units/ping: %v", errP2))
	} else {
		printRemoteAllowlist("primary-sp-ps", outP2, "primary peer", "unit ")
	}
	if err := checkpointSuccess(&prev, peerID, pack.AgentID, o.SecondaryHost, StageNetworkVerified); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "==> wait secondary online on primary (heartbeat)")
	if pack.AgentID == "" {
		return failDeploy(&prev, peerID, pack.AgentID, o.SecondaryHost, fmt.Errorf("prepare-pack missing agent_id — refuse to treat any online secondary as this deploy"))
	}
	// Exact AgentID + online + fresh last_seen (seen= unix, within 120s) after SP switch; allow 10m for cold mTLS startup.
	waitCmd := fmt.Sprintf(`ok=0
id=%s
now=$(date +%%s)
for i in $(seq 1 120); do
  st=$(netductor secondary status 2>/dev/null || true)
  echo "$st"
  if printf '%%s\n' "$st" | awk -F '\t' -v id="$id" -v now="$now" '
    $1 == id && $3 == "online" {
      for (i=1;i<=NF;i++) if ($i ~ /^seen=/) {
        split($i, a, "="); age = now - a[2];
        if (age >= 0 && age <= 120) found=1
      }
    }
    END { exit !found }'; then
    ok=1
    break
  fi
  sleep 5
  now=$(date +%%s)
done
test "$ok" = 1`, ShellQuote(pack.AgentID))
	out, err = runSSHOnPort(pPort, "", o.PrimaryKey, o.PrimaryUser, o.PrimaryHost, waitCmd, o.PrimaryKeyPassphrase)
	if err != nil {
		return failDeploy(&prev, peerID, pack.AgentID, o.SecondaryHost, safeStageErrOut("heartbeat", "wait", err, out))
	}
	printRemoteAllowlist("heartbeat", out, pack.AgentID, "online")

	if err := checkpointSuccess(&prev, peerID, pack.AgentID, o.SecondaryHost, StageHeartbeatVerified); err != nil {
		return err
	}

	// Profile material readiness only; peers.json keeps B out of /sub until explicit promotion.
	fmt.Fprintln(os.Stderr, "==> check secondary profile readiness (PBK/SID/sing-box)")
	readyCmd := fmt.Sprintf(`set -e
id=%s
ip=%s
f=/var/lib/netductor/secondary/devices.json
test -f "$f"
python3 -c '
import json,sys,time,os
id,ip=sys.argv[1],sys.argv[2]
last="agent id not in registry"
for attempt in range(60):
    try:
        with open("/var/lib/netductor/secondary/devices.json") as f:
            r=json.load(f)
        devs=r.get("devices") or []
        d=next((x for x in devs if x.get("id")==id), None)
        if not d:
            last="agent id not in registry"
        elif (d.get("public_ip") or "") != ip:
            last="public_ip mismatch"
        elif not (d.get("pbk") or "").strip():
            last="empty pbk — subscription would omit this secondary"
        elif not (d.get("sid") or "").strip():
            last="empty sid — subscription would omit this secondary"
        elif not d.get("singbox_ok"):
            last="singbox_ok=false"
        else:
            print("profile ready id=%%s ip=%%s pbk_len=%%d"%%(id,ip,len(d.get("pbk") or "")))
            sys.exit(0)
    except Exception as e:
        last="devices registry unavailable or invalid: "+type(e).__name__
    if attempt < 59:
        time.sleep(5)
raise SystemExit(last)
' "$id" "$ip"
`, ShellQuote(pack.AgentID), ShellQuote(o.SecondaryHost))
	outReady, errReady := runSSHOnPort(pPort, "", o.PrimaryKey, o.PrimaryUser, o.PrimaryHost, readyCmd, o.PrimaryKeyPassphrase)
	if errReady != nil {
		return failDeploy(&prev, peerID, pack.AgentID, o.SecondaryHost, fmt.Errorf("secondary profile material incomplete: %w", errReady))
	}
	printRemoteAllowlist("profile-ready", outReady, "profile ready")

	// DNS cutover requires shared VPN hostname — warn only (deploy does not cut over DNS).
	hostNote := `set -e
h=""
if [ -n "${NETDUCTOR_VPN_HOST:-}" ]; then h="$NETDUCTOR_VPN_HOST"; fi
if [ -z "$h" ] && [ -f /etc/netductor/vpn_hostname ]; then h=$(tr -d "\n" </etc/netductor/vpn_hostname); fi
if [ -z "$h" ]; then
  echo "NOTE: no NETDUCTOR_VPN_HOST / vpn_hostname — client profiles may use direct secondary IP; DNS cutover alone will not switch them"
else
  echo "vpn_hostname=$h (DNS cutover targets this name; profiles use B Reality keys after promote)"
fi
`
	if outH, errH := runSSHOnPort(pPort, "", o.PrimaryKey, o.PrimaryUser, o.PrimaryHost, hostNote, o.PrimaryKeyPassphrase); errH == nil {
		printVPNHostnameStatus(outH)
	}

	if err := checkpointDeployComplete(&prev, peerID, pack.AgentID, o.SecondaryHost); err != nil {
		return err
	}

	if reg := strings.TrimSpace(o.Region); reg != "" && pack.AgentID != "" {
		cmd := fmt.Sprintf("netductor secondary region %s %s", shellQuote(pack.AgentID), shellQuote(reg))
		if outR, errR := runSSHOnPort(pPort, "", o.PrimaryKey, o.PrimaryUser, o.PrimaryHost, cmd, o.PrimaryKeyPassphrase); errR != nil {
			fmt.Fprintf(os.Stderr, "warn: set region on primary: %v (%s)\n", errR, strings.TrimSpace(outR))
		} else {
			fmt.Fprintf(os.Stderr, "==> region %s → %s\n", pack.AgentID, reg)
		}
	}

	fmt.Fprintln(os.Stderr, "==> deploy complete — peer stays prepared (not promoted); live egress unchanged")
	fmt.Fprintf(os.Stderr, "    next (on primary), in order:\n")
	fmt.Fprintf(os.Stderr, "      1) netductor svc-paths peer status\n")
	fmt.Fprintf(os.Stderr, "      2) netductor svc-paths peer validate %s\n", peerID)
	fmt.Fprintf(os.Stderr, "      3) test client via IP %s (not DNS) with B Reality params\n", o.SecondaryHost)
	fmt.Fprintf(os.Stderr, "      4) netductor svc-paths peer ready %s\n", peerID)
	fmt.Fprintf(os.Stderr, "      5) netductor vpn egress-preview   # /sub order + Reality parity\n")
	fmt.Fprintf(os.Stderr, "      6) netductor svc-paths peer promote %s\n", peerID)
	fmt.Fprintf(os.Stderr, "      7) refresh client subscription; then DNS A → %s if vpn_hostname is used\n", o.SecondaryHost)
	fmt.Fprintf(os.Stderr, "    note: public surface may include :443 (Reality), :52222 (SSH), :%d (PS WSS)\n", mat.WSSPS)
	return nil
}

func isSSHHostKeyError(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "host key") ||
		strings.Contains(s, "known_hosts") ||
		strings.Contains(s, "remote host identification has changed") ||
		strings.Contains(s, "someone is doing something nasty")
}

func expandUserPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return p
	}
	if strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err == nil && home != "" {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func primarySSHPort(o SecondaryOpts) (string, error) {
	port := o.PrimarySSHPort
	if port == 0 {
		port = 52222
	}
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("primary SSH port %d invalid (need 1-65535; 0 means default)", port)
	}
	return fmt.Sprintf("%d", port), nil
}
