package secondary

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"bufio"
	"strconv"
	"sync"

	"github.com/PavelNeyman/netductor/internal/aptguard"
	"github.com/PavelNeyman/netductor/internal/integrity"
	"github.com/PavelNeyman/netductor/internal/mtls"
	"github.com/PavelNeyman/netductor/internal/download"
	"github.com/PavelNeyman/netductor/internal/paths"
	"github.com/PavelNeyman/netductor/internal/sbpin"
	"github.com/PavelNeyman/netductor/internal/svcpaths"
	"github.com/PavelNeyman/netductor/internal/version"
	"github.com/PavelNeyman/netductor/internal/vpn"
)

// AgentLoop runs on RU VPS: heartbeat + pull config when version drifts.
var secondaryTLSHandshakeSucceeded atomic.Bool
var installSingBoxBusy atomic.Bool

func recoverInterruptedSingBoxInstall() { sbpin.RecoverInterrupted() }

func agentHTTPClient() *http.Client {
	c := &http.Client{Timeout: 20 * time.Second}
	if mtls.ClientReady() {
		if tlsCfg, err := mtls.ClientTLSConfig(); err == nil {
			tlsCfg.VerifyConnection = func(tls.ConnectionState) error {
				secondaryTLSHandshakeSucceeded.Store(true)
				return nil
			}
			c.Transport = &http.Transport{TLSClientConfig: tlsCfg}
		}
	}
	return c
}

var uplinkFailStreak int

func probePrimaryUplink(coreBase string) (ok bool, rttMs float64) {
	hostport := strings.TrimPrefix(strings.TrimPrefix(coreBase, "https://"), "http://")
	host := hostport
	if i := strings.LastIndex(hostport, ":"); i > 0 {
		host = hostport[:i]
	}
	if host == "" {
		return false, 0
	}
	t0 := time.Now()
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, "443"), 5*time.Second)
	rttMs = float64(time.Since(t0).Milliseconds())
	if err != nil {
		return false, rttMs
	}
	_ = c.Close()
	return true, rttMs
}

func agentDefaultRouteIface() string {
	b, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[1] == "00000000" {
			return f[0]
		}
	}
	return ""
}

var (
	agentIfaceLastMu sync.Mutex
	agentIfaceLast   = map[string]struct {
		rx, tx uint64
		at     time.Time
	}{}
)

func agentIfaceRateBps(name string) (rxBps, txBps float64) {
	f, err := os.Open("/proc/net/dev")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	var rx, tx uint64
	found := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.Contains(line, name+":") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) < 10 {
			continue
		}
		rx, _ = strconv.ParseUint(parts[1], 10, 64)
		tx, _ = strconv.ParseUint(parts[9], 10, 64)
		found = true
		break
	}
	if !found {
		return 0, 0
	}
	now := time.Now()
	agentIfaceLastMu.Lock()
	defer agentIfaceLastMu.Unlock()
	prev, had := agentIfaceLast[name]
	agentIfaceLast[name] = struct {
		rx, tx uint64
		at     time.Time
	}{rx, tx, now}
	if !had || now.Sub(prev.at) < time.Second {
		return 0, 0
	}
	dt := now.Sub(prev.at).Seconds()
	if dt <= 0 {
		return 0, 0
	}
	var drx, dtx float64
	if rx >= prev.rx {
		drx = float64(rx - prev.rx)
	}
	if tx >= prev.tx {
		dtx = float64(tx - prev.tx)
	}
	return drx / dt * 8, dtx / dt * 8
}

func agentEgressRates() (rx, tx float64) {
	iface := agentDefaultRouteIface()
	if iface == "" {
		return 0, 0
	}
	return agentIfaceRateBps(iface)
}

// scrapeLocalUserTraffic reads sing-box clash_api on loopback (C11). Best-effort.
func scrapeLocalUserTraffic() []UserTraffic {
	addr := "127.0.0.1:9090"
	if v := strings.TrimSpace(os.Getenv("NETDUCTOR_CLASH_API")); v != "" && v != "off" && v != "0" {
		if strings.Contains(v, ":") && !strings.HasPrefix(v, "0.0.0.0") {
			addr = v
			if strings.HasPrefix(addr, "127.0.0.1:") || strings.HasPrefix(addr, "localhost:") {
				// ok
			} else if i := strings.LastIndex(v, ":"); i > 0 {
				addr = "127.0.0.1" + v[i:]
			}
		}
	}
	client := &http.Client{Timeout: 600 * time.Millisecond}
	req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/connections", nil)
	if err != nil {
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil
	}
	var raw map[string]any
	if json.Unmarshal(body, &raw) != nil {
		return nil
	}
	conns, _ := raw["connections"].([]any)
	byUser := map[string]*UserTraffic{}
	for _, c := range conns {
		m, _ := c.(map[string]any)
		if m == nil {
			continue
		}
		user, uuid := "unknown", ""
		if meta, _ := m["metadata"].(map[string]any); meta != nil {
			if u, ok := meta["user"].(string); ok && strings.TrimSpace(u) != "" {
				user = strings.TrimSpace(u)
			}
			for _, k := range []string{"uuid", "UUID", "uid"} {
				if v, ok := meta[k].(string); ok && strings.TrimSpace(v) != "" {
					uuid = strings.TrimSpace(v)
					break
				}
			}
			if user == "" || user == "unknown" {
				if uuid != "" {
					user = uuid
				} else if sip, ok := meta["sourceIP"].(string); ok && strings.TrimSpace(sip) != "" {
					// host is destination — do not use it as user identity
					user = "client:" + strings.TrimSpace(sip)
				}
			}
		}
		var up, down int64
		switch v := m["upload"].(type) {
		case float64:
			up = int64(v)
		case int64:
			up = v
		}
		switch v := m["download"].(type) {
		case float64:
			down = int64(v)
		case int64:
			down = v
		}
		if p := byUser[user]; p != nil {
			p.Up += up
			p.Down += down
		} else {
			byUser[user] = &UserTraffic{User: user, UUID: uuid, Up: up, Down: down}
		}
	}
	out := make([]UserTraffic, 0, len(byUser))
	for _, p := range byUser {
		out = append(out, *p)
	}
	// keep heartbeat small
	if len(out) > 32 {
		out = out[:32]
	}
	return out
}

func AgentLoop(coreBase, token string, interval time.Duration) {
	recoverInterruptedSingBoxInstall()
	vpn.EnsureReverseBridge()
	go StartRecoveryServer()
	StartLocalStatusServer()
	if interval < 10*time.Second {
		interval = 30 * time.Second
	}
	if _, err := mtls.ClientTLSConfig(); err != nil && restorePreviousMTLSMaterial() {
		fmt.Fprintln(os.Stderr, "recovered interrupted mTLS material installation")
	}
	client := agentHTTPClient()
	consecutiveAgentErrors := 0
	if mtls.ClientReady() {
		// Always use mTLS agent port; never plain :8788 when client certs exist.
		hostport := strings.TrimPrefix(strings.TrimPrefix(coreBase, "https://"), "http://")
		host := hostport
		if i := strings.LastIndex(hostport, ":"); i > 0 {
			host = hostport[:i]
		}
		coreBase = "https://" + host + ":" + mtls.AgentTLSPort
	}
	applied := 0
	var lastDone string
	var lastOK bool
	var lastLog string
	for {
		var tickErr error
		for _, base := range coreEndpointList(coreBase) {
			tickErr = agentTick(client, base, token, &applied, &lastDone, &lastOK, &lastLog)
			if tickErr == nil {
				if base != coreBase {
					coreBase = base
				}
				break
			}
		}
		if err := tickErr; err != nil {
			consecutiveAgentErrors++
			fmt.Fprintf(os.Stderr, "agent tick: %v\n", err)
			if consecutiveAgentErrors >= 3 && !secondaryTLSHandshakeSucceeded.Load() && restorePreviousMTLSMaterial() {
				fmt.Fprintln(os.Stderr, "mTLS refresh did not reconnect; restored previous client material")
				client = agentHTTPClient()
				consecutiveAgentErrors = 0
			}
		} else {
			consecutiveAgentErrors = 0
		}
		time.Sleep(interval)
	}
}

func agentTick(client *http.Client, coreBase, token string, applied *int, lastDone *string, lastOK *bool, lastLog *string) error {
	// Re-read preferred core URL each tick (failover may switch SP↔PS tunnel)
	if b, err := os.ReadFile("/etc/netductor/secrets/secondary_core_url"); err == nil {
		if s := strings.TrimSpace(string(b)); s != "" {
			coreBase = s
		}
	}
	// Service-plane health + failover state machine + apply (user uplink / agent URL)
	if _, sum, err := svcpaths.RunSecondaryCycle(); err != nil {
		fmt.Fprintf(os.Stderr, "svc-paths cycle: %v\n", err)
	} else if sum != "" && sum != "failover disabled" {
		// log only on action changes — Tick sets last_action
		st := svcpaths.LoadState()
		if st.LastAction != "" && st.LastAction != "none" {
			fmt.Fprintf(os.Stderr, "svc-paths: %s\n", sum)
		}
	}
	coreBase = strings.TrimRight(coreBase, "/")
	if mtls.ClientReady() {
		hostport := strings.TrimPrefix(strings.TrimPrefix(coreBase, "https://"), "http://")
		host := hostport
		if i := strings.LastIndex(hostport, ":"); i > 0 {
			host = hostport[:i]
		}
		coreBase = "https://" + host + ":" + mtls.AgentTLSPort
	}
	pub := readSecret("singbox_reality_public")
	sid := readSecret("singbox_short_id")
	sni := strings.TrimSpace(readFile(filepath.Join(paths.EtcDir(), "secrets", "singbox_reality_sni")))
	if sni == "" {
		sni = "ya.ru"
	}
	ip := publicIP()
	sbOK := false
	if out, err := exec.Command("systemctl", "is-active", "sing-box").Output(); err == nil {
		sbOK = strings.TrimSpace(string(out)) == "active"
	}
	sbVer := ""
	if vout, err := exec.Command("sing-box", "version").CombinedOutput(); err == nil {
		sbVer = extractSingBoxVer(string(vout))
	}
	// Uplink health: tunnel-only — SP then PS from this peer's material slot.
	// Corrupt material → uplink down (do not probe legacy slot 0).
	upOK := false
	pSP, pPS, addrErr := svcpaths.PrimaryTunnelAddrsStrict()
	if addrErr != nil {
		fmt.Fprintf(os.Stderr, "uplink probe: material: %v\n", addrErr)
	} else if pSP != "" && exec.Command("ping", "-c", "1", "-W", "2", pSP).Run() == nil {
		upOK = true
	} else if pPS != "" && exec.Command("ping", "-c", "1", "-W", "2", pPS).Run() == nil {
		upOK = true
	}
	if upOK {
		uplinkFailStreak = 0
	} else {
		uplinkFailStreak++
		fmt.Fprintf(os.Stderr, "service-plane tunnel probe (SP/PS) failed; fail streak=%d\n", uplinkFailStreak)
		// CF-2: SP/PS is control-plane (agent↔primary via WG). Do NOT restart sing-box
		// on fail streak — that drops user VLESS sessions while public :443 may be fine.
		// Path switching remains in svcpaths.RunSecondaryCycle; heartbeat reports UplinkOK=false.
		if uplinkFailStreak >= 3 {
			uplinkFailStreak = 0
		}
	}
	cpu, memU, memT, load1 := sampleMetrics()
	mm := vpn.CollectMismatch(30)
	// T2 metrics: S→P face RTT (independent of SP/PS control path) + egress rates.
	_, faceRTT := probePrimaryUplink(coreBase)
	rxBps, txBps := agentEgressRates()
	users := scrapeLocalUserTraffic()
	body, _ := json.Marshal(HeartbeatIn{
		PublicIP: ip, PBK: pub, SID: sid, SNI: sni,
		Version: version.Release, SingBoxOK: sbOK, SingBoxVer: sbVer, UplinkOK: upOK, ConfigVer: *applied,
		UplinkRTTMs: faceRTT, EgressRxBps: rxBps, EgressTxBps: txBps,
		UserTraffic: users,
		CPUPercent:  cpu, MemUsedMB: memU, MemTotalMB: memT, Load1: load1,
		CmdDone: *lastDone, CmdOK: *lastOK, CmdLog: *lastLog,
		MismatchTotal: mm.Total, MismatchByIP: mm.ByIP,
		RecoveryFP: readRecoveryFingerprint(),
	})
	req, err := http.NewRequest(http.MethodPost, coreBase+"/api/secondary/agent/heartbeat", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		// Keep lastDone for retry on next tick (API restart during stack apply / backup_pull).
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return fmt.Errorf("heartbeat %s: %s", resp.Status, string(raw))
	}
	// Only clear after primary accepted heartbeat (CmdDone delivered).
	*lastDone, *lastOK, *lastLog = "", false, ""
	var hr struct {
		ConfigVer             int             `json:"config_ver"`
		NeedSync              bool            `json:"need_sync"`
		MTLSConfirmed         bool            `json:"mtls_rollover_confirmed"`
		MTLSMaterialConfirmed bool            `json:"mtls_material_confirmed"`
		DesiredHostname       string          `json:"desired_hostname"`
		DesiredRelease        string          `json:"desired_release"`
		Commands              []string        `json:"commands"`
		FailoverPolicy        json.RawMessage `json:"failover_policy"`
	}
	_ = json.Unmarshal(raw, &hr)
	if hr.MTLSConfirmed || hr.MTLSMaterialConfirmed {
		cleanupPreviousMTLSMaterial()
	}
	if hn := strings.TrimSpace(hr.DesiredHostname); hn != "" {
		_ = applyHostname(hn)
	}
	if len(hr.FailoverPolicy) > 2 {
		_ = applyFailoverPolicy(hr.FailoverPolicy)
	}
	// desired_release is informational only — never auto-upgrade.
	// Version changes only via explicit agent command (upgrade / upgrade:vX) from operator.
	_ = hr.DesiredRelease
	// TTL only when no local install goroutine (avoid race with late MarkDone).
	if !installSingBoxBusy.Load() {
		sbpin.ExpireRunning()
	}
	if st, ok := sbpin.PeekFinished(); ok {
		if err := reportCmdDone(client, coreBase, token, "install:singbox", st.OK, st.Log, ip, pub, sid, sni, sbOK, *applied, cpu, memU, memT, load1); err == nil {
			sbpin.AckFinished(st)
		}
	}
	for _, c := range hr.Commands {
		ok, log := runAgentCmd(c)
		// install:singbox starts in background — final result comes from journal only (M1/M3).
		if c == "install:singbox" && strings.Contains(log, "started background") {
			continue
		}
		*lastDone, *lastOK, *lastLog = c, ok, log
		if err := reportCmdDone(client, coreBase, token, c, ok, log, ip, pub, sid, sni, sbOK, *applied, cpu, memU, memT, load1); err != nil {
			continue
		}
		*lastDone, *lastOK, *lastLog = "", false, ""
	}
	if hr.NeedSync || hr.ConfigVer > *applied {
		if err := pullAndApply(client, coreBase, token); err != nil {
			return err
		}
		*applied = hr.ConfigVer
	}
	return nil
}

func pullAndApply(client *http.Client, coreBase, token string) error {
	req, err := http.NewRequest(http.MethodGet, coreBase+"/api/secondary/agent/config", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return fmt.Errorf("config %s: %s", resp.Status, string(raw))
	}
	var b vpn.SecondaryBundle
	if err := json.Unmarshal(raw, &b); err != nil {
		return err
	}
	priv := readSecret("singbox_reality_private")
	sid := readSecret("singbox_short_id")
	if err := vpn.WriteSecondarySingBox(&b, priv, sid); err != nil {
		return err
	}
	// CF-9: do not advance applied marker if restart fails — next tick retries.
	if out, err := exec.Command("systemctl", "restart", "sing-box").CombinedOutput(); err != nil {
		return fmt.Errorf("sing-box restart after config pull: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.Command("systemctl", "is-active", "sing-box").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "active" {
		return fmt.Errorf("sing-box not active after restart: %s", strings.TrimSpace(string(out)))
	}
	if err := os.WriteFile(filepath.Join(paths.SecondaryDir(), "bundle.json"), raw, 0o600); err != nil {
		return fmt.Errorf("write bundle.json after successful restart: %w", err)
	}
	return nil
}

func readSecret(name string) string {
	return paths.ReadSecret(name)
}
func readFile(p string) string {
	b, _ := os.ReadFile(p)
	return string(b)
}
func publicIP() string {
	// The deploy's explicit host identity is authoritative. A VPS may have
	// multiple egress addresses or a provider NAT address that differs from
	// the address used for the peer/firewall identity.
	if v := strings.TrimSpace(readSecret("public_ip")); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("PUBLIC_IP")); v != "" {
		return v
	}
	out, err := exec.Command("curl", "-4", "-fsS", "--max-time", "5", "https://ifconfig.me").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func sampleMetrics() (cpu float64, memUsed, memTotal int64, load1 float64) {
	// loadavg
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		fmt.Sscanf(string(b), "%f", &load1)
	}
	// meminfo
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		var total, avail int64
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "MemTotal:") {
				fmt.Sscanf(line, "MemTotal: %d", &total)
			}
			if strings.HasPrefix(line, "MemAvailable:") {
				fmt.Sscanf(line, "MemAvailable: %d", &avail)
			}
		}
		memTotal = total / 1024
		if total > 0 {
			memUsed = (total - avail) / 1024
		}
	}
	cpu = load1 * 50 // rough indicator on small VPS
	if cpu > 100 {
		cpu = 100
	}
	return
}

func applyHostname(hn string) error {
	hn = strings.TrimSpace(hn)
	if hn == "" {
		return nil
	}
	_ = exec.Command("hostnamectl", "set-hostname", hn).Run()
	_ = os.WriteFile("/etc/hostname", []byte(hn+"\n"), 0o644)
	return nil
}

func reportCmdDone(client *http.Client, coreBase, token, cmd string, ok bool, log, ip, pub, sid, sni string, sbOK bool, applied int, cpu float64, memU, memT int64, load1 float64) error {
	upOK, upRTT := probePrimaryUplink(coreBase)
	rxBps, txBps := agentEgressRates()
	sbVer := ""
	if vout, err := exec.Command("sing-box", "version").CombinedOutput(); err == nil {
		sbVer = extractSingBoxVer(string(vout))
	}
	body, _ := json.Marshal(HeartbeatIn{
		PublicIP: ip, PBK: pub, SID: sid, SNI: sni,
		Version: version.Release, SingBoxOK: sbOK, SingBoxVer: sbVer, UplinkOK: upOK, ConfigVer: applied,
		UplinkRTTMs: upRTT, EgressRxBps: rxBps, EgressTxBps: txBps,
		CPUPercent: cpu, MemUsedMB: memU, MemTotalMB: memT, Load1: load1,
		CmdDone: cmd, CmdOK: ok, CmdLog: log,
	})
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(coreBase, "/")+"/api/secondary/agent/heartbeat", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	return nil
}

func runAgentCmd(cmd string) (ok bool, log string) {
	cmd = strings.TrimSpace(cmd)
	switch cmd {
	case "reboot":
		go func() {
			time.Sleep(2 * time.Second)
			_ = exec.Command("systemctl", "reboot").Run()
		}()
		return true, "reboot scheduled in 2s"
	case "upgrade":
		return secondaryUpgrade("")
	case "mtls_refresh":
		return secondaryMTLSRefresh()
	case "backup_pull":
		return secondaryBackupPull()
	case "metrics":
		return true, "metrics on next heartbeat"
	case "aptguard_scan":
		host, _ := os.Hostname()
		if host == "" {
			host = "local"
		}
		rep, _, err := aptguard.RunLocalScan(paths.StateDir(), host, "/")
		if err != nil {
			return false, err.Error()
		}
		nFail, nWarn := 0, 0
		for _, f := range rep.Findings {
			if f.Severity == aptguard.SevFail {
				nFail++
			} else if f.Severity == aptguard.SevWarn {
				nWarn++
			}
		}
		return rep.Status != aptguard.SevFail, fmt.Sprintf("status=%s fail=%d warn=%d findings=%d policy_v=%d checked=%s",
			rep.Status, nFail, nWarn, len(rep.Findings), rep.PolicyVersion, rep.CheckedAt.UTC().Format(time.RFC3339))
	case "journal":
		out, err := exec.Command("journalctl", "-u", "sing-box", "-u", "netductor-secondary-agent", "-n", "60", "--no-pager", "-o", "short-iso").CombinedOutput()
		return err == nil || len(out) > 0, string(out)
	case "install:singbox":
		return secondaryInstallSingBox()
	case "ssh_keys":
		body := integrity.AuthorizedKeysBody()
		if body == "" {
			return false, "no authorized_keys"
		}
		return true, body
	default:
		if strings.HasPrefix(cmd, "backup_pull:") {
			cid := strings.TrimPrefix(cmd, "backup_pull:")
			ok, log := secondaryBackupPull()
			if cid != "" {
				log = strings.TrimSpace(log) + " cmd_id=" + cid
			}
			return ok, log
		}
		if strings.HasPrefix(cmd, "upgrade:") {
			return secondaryUpgrade(strings.TrimPrefix(cmd, "upgrade:"))
		}
		if strings.HasPrefix(cmd, "prepare:") {
			return secondaryPrepare(strings.TrimPrefix(cmd, "prepare:"))
		}
		if strings.HasPrefix(cmd, "ssh_allowlist:") {
			b64 := strings.TrimPrefix(cmd, "ssh_allowlist:")
			if err := integrity.ApplyAllowlistFromB64(b64); err != nil {
				return false, err.Error()
			}
			return true, "ssh allowlist applied + enforced"
		}
		if cmd == "backup_local" {
			path, err := secondaryBackupLocal()
			if err != nil {
				return false, err.Error()
			}
			return true, path
		}
		if strings.HasPrefix(cmd, "restart:") {
			unit := strings.TrimPrefix(cmd, "restart:")
			// allowlist only netductor-related units
			allowed := map[string]bool{
				"sing-box":                  true,
				"netductor-secondary-agent": true,
				"netductor-api":             true,
				"netductor-telegram-bot":    true,
				"blocky":                    true,
			}
			if !allowed[unit] {
				return false, "restart denied: unit not in allowlist: " + unit
			}
			out, err := exec.Command("systemctl", "restart", unit).CombinedOutput()
			return err == nil, string(out)
		}
		return false, "unknown cmd: " + cmd
	}
}


// secondaryInstallSingBox upgrades sing-box to the pin baked into this netductor binary.
// Flow: prev → netductor install singbox-bin → check → restart or restore.
func secondaryInstallSingBox() (bool, string) {
	// Binary-only pin path — NEVER "netductor install singbox" (ApplyConfig would rewrite secondary config).
	if !installSingBoxBusy.Load() {
		sbpin.ExpireRunning()
	}
	// Deliver pending result first — never overwrite unacked final (M1).
	if st, ok := sbpin.PeekFinished(); ok {
		return false, "previous install result pending delivery (gen=" + itoa64(st.Gen) + ")"
	}
	if sbpin.IsRunning() {
		return false, "install:singbox already in progress"
	}
	if !installSingBoxBusy.CompareAndSwap(false, true) {
		return false, "install:singbox already in progress"
	}

	nd := "/usr/local/bin/netductor"
	if _, err := os.Stat(nd); err != nil {
		nd = "netductor"
	}

	if err := sbpin.MarkRunning("started"); err != nil {
		installSingBoxBusy.Store(false)
		if err == sbpin.ErrPendingDelivery {
			return false, err.Error()
		}
		return false, "journal: " + err.Error()
	}

	go func() {
		defer installSingBoxBusy.Store(false)
		const bin = "/usr/local/bin/sing-box"
		const prev = "/usr/local/bin/sing-box.prev"
		const cfg = "/usr/local/etc/sing-box/config.json"
		var log strings.Builder

		beforeVer := ""
		if out, err := exec.Command(bin, "version").CombinedOutput(); err == nil {
			beforeVer = extractSingBoxVer(string(out))
			log.WriteString("before=" + beforeVer + "\n")
		}

		if st, err := os.Stat(bin); err == nil && st.Mode().IsRegular() {
			if b, err := os.ReadFile(bin); err == nil && len(b) > 0 {
				_ = os.WriteFile(prev, b, 0o755)
				log.WriteString("prev binary saved\n")
			}
		}

		ctx, cancel := context.WithTimeout(context.Background(), 18*time.Minute)
		defer cancel()
		out, err := exec.CommandContext(ctx, nd, "install", "singbox-bin").CombinedOutput()
		if ctx.Err() == context.DeadlineExceeded {
			log.Write(out)
			log.WriteString("\ninstall error: timeout (18m)\n")
			_ = sbpin.MarkDone(false, log.String())
			return
		}
		log.Write(out)
		if err != nil {
			log.WriteString("\ninstall error: " + err.Error())
			_ = sbpin.MarkDone(false, log.String())
			return
		}
		if _, err := os.Stat(bin + ".prev"); err == nil {
			_ = os.Rename(bin+".prev", prev)
		}

		afterVer := ""
		if aout, aerr := exec.Command(bin, "version").CombinedOutput(); aerr == nil {
			afterVer = extractSingBoxVer(string(aout))
		}
		installSkipped := strings.Contains(string(out), "already at pin") || strings.Contains(string(out), "skip download")
		unchanged := beforeVer != "" && beforeVer == afterVer

		checkOut, checkErr := exec.Command(bin, "check", "-c", cfg).CombinedOutput()
		log.WriteString("\n--- sing-box check ---\n")
		log.Write(checkOut)
		if checkErr != nil {
			log.WriteString("\ncheck failed — restoring prev if present\n")
			if pb, err := os.ReadFile(prev); err == nil && len(pb) > 0 {
				_ = os.WriteFile(bin, pb, 0o755)
				_, _ = exec.Command("systemctl", "restart", "sing-box").CombinedOutput()
				log.WriteString("restored prev + restart\n")
			}
			_ = sbpin.MarkDone(false, log.String())
			return
		}

		if installSkipped || unchanged {
			log.WriteString("\nalready at pin — skip restart\n")
			log.WriteString("after=" + afterVer + "\n")
			active, _ := exec.Command("systemctl", "is-active", "sing-box").CombinedOutput()
			log.WriteString("active=" + strings.TrimSpace(string(active)) + "\n")
			ok := strings.TrimSpace(string(active)) == "active"
			if ok {
				if err := integrity.UpdateFileHashes([]string{"/usr/local/bin/sing-box"}); err != nil {
					log.WriteString("integrity sing-box hash: " + err.Error() + "\n")
				} else {
					log.WriteString("integrity sing-box hash updated\n")
				}
				log.WriteString("result=ok\n")
			} else {
				log.WriteString("result=fail\n")
			}
			_ = sbpin.MarkDone(ok, log.String())
			return
		}

		restOut, restErr := exec.Command("systemctl", "restart", "sing-box").CombinedOutput()
		log.WriteString("\n--- restart ---\n")
		log.Write(restOut)
		if restErr != nil {
			log.WriteString("\nrestart error: " + restErr.Error())
			if pb, err := os.ReadFile(prev); err == nil && len(pb) > 0 {
				_ = os.WriteFile(bin, pb, 0o755)
				_, _ = exec.Command("systemctl", "restart", "sing-box").CombinedOutput()
				log.WriteString("restored prev after failed restart\n")
			}
			_ = sbpin.MarkDone(false, log.String())
			return
		}
		verOut, _ := exec.Command(bin, "version").CombinedOutput()
		log.WriteString("\n--- version ---\n")
		log.Write(verOut)
		active, _ := exec.Command("systemctl", "is-active", "sing-box").CombinedOutput()
		log.WriteString("active=" + strings.TrimSpace(string(active)) + "\n")
		ok := strings.TrimSpace(string(active)) == "active"
		if ok {
			if err := integrity.UpdateFileHashes([]string{"/usr/local/bin/sing-box"}); err != nil {
				log.WriteString("integrity sing-box hash: " + err.Error() + "\n")
			} else {
				log.WriteString("integrity sing-box hash updated\n")
			}
			log.WriteString("result=ok\n")
		} else {
			log.WriteString("result=fail\n")
		}
		_ = sbpin.MarkDone(ok, log.String())
	}()

	return true, "started background install:singbox (binary-only); final result via journal on next heartbeat / TG alert"
}


func itoa64(n uint64) string { return strconv.FormatUint(n, 10) }

func extractSingBoxVer(versionOutput string) string {
	for _, line := range strings.Split(versionOutput, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		for i, f := range fields {
			if strings.EqualFold(f, "version") && i+1 < len(fields) {
				return strings.TrimPrefix(fields[i+1], "v")
			}
		}
	}
	return ""
}


func VersionHint() string {
	if v := strings.TrimSpace(os.Getenv("NETDUCTOR_VERSION")); v != "" {
		return strings.TrimPrefix(v, "v")
	}
	if b, err := os.ReadFile("/etc/netductor/VERSION"); err == nil {
		if v := strings.TrimSpace(string(b)); v != "" {
			return strings.TrimPrefix(v, "v")
		}
	}
	return version.Release
}

// secondaryUpgrade downloads node+agent from GitHub Release (no apt storm).
// tag empty → VersionHint / latest file VERSION.

// secondaryPrepare downloads release assets into durable stage dir and writes ready.json.
// Does not replace live binaries (fleet prepare phase A).
func secondaryPrepare(tag string) (bool, string) {
	var log strings.Builder
	tag = strings.TrimSpace(strings.TrimPrefix(tag, "v"))
	if tag == "" {
		return false, "prepare denied: empty version"
	}
	for _, r := range tag {
		if (r < '0' || r > '9') && r != '.' {
			return false, "prepare denied: invalid version characters"
		}
	}
	parts := strings.Split(tag, ".")
	for _, part := range parts {
		if part == "" {
			return false, "prepare denied: malformed version"
		}
	}
	arch := runtime.GOARCH
	if arch != "amd64" && arch != "arm64" {
		return false, "prepare denied: unsupported architecture " + arch
	}
	fullTag := "v" + tag
	stageRoot := filepath.Join(paths.StateDir(), "stage", fullTag)
	readyFile := filepath.Join(stageRoot, "ready.json")
	// Idempotent: ready.json + staged binary still present.
	stableCached := filepath.Join(stageRoot, "netductor")
	if b, err := os.ReadFile(readyFile); err == nil {
		if strings.Contains(string(b), `"state": "ready"`) || strings.Contains(string(b), `"state":"ready"`) {
			if st, err := os.Stat(stableCached); err == nil && st.Mode().IsRegular() && st.Size() > 1024 {
				log.WriteString("prepare ready (cached) tag=" + fullTag + " state=ready\n")
				return true, log.String()
			}
			log.WriteString("prepare cache invalid: ready without staged binary — re-download\n")
		}
	}
	if err := os.MkdirAll(stageRoot, 0o700); err != nil {
		return false, "prepare mkdir: " + err.Error()
	}
	nodeAsset := "netductor-linux-" + arch
	base := "https://github.com/PavelNeyman/netductor/releases/download/" + fullTag + "/"
	log.WriteString(fmt.Sprintf("prepare tag=%s arch=%s stage=%s\n", fullTag, arch, stageRoot))

	download := func(asset string) (string, error) {
		dest := filepath.Join(stageRoot, asset)
		url := base + asset
		mode := os.FileMode(0)
		if asset != "SHA256SUMS" {
			mode = 0o755
		}
		if err := download.Get(url, dest, download.Options{Timeout: 3 * time.Minute, FileMode: mode}); err == nil {
			log.WriteString("prepare download source=go\n")
		} else {
			log.WriteString("prepare download go failed: " + err.Error() + "\n")
			cmd := exec.Command("curl", "-fL", "--proto", "=https", "--proto-redir", "=https", "--connect-timeout", "20", "--max-time", "180", "-o", dest, url)
			out, errCurl := cmd.CombinedOutput()
			log.Write(out)
			if errCurl != nil {
				if _, lookErr := exec.LookPath("wget"); lookErr != nil {
					return "", fmt.Errorf("%s: go=%v curl=%v (wget not installed)", asset, err, errCurl)
				}
				cmd = exec.Command("wget", "--https-only", "--timeout=30", "--tries=2", "-O", dest, url)
				out, errW := cmd.CombinedOutput()
				log.Write(out)
				if errW != nil {
					return "", fmt.Errorf("%s: go=%v curl=%v wget=%v", asset, err, errCurl, errW)
				}
			}
		}
		st, err := os.Stat(dest)
		minSz := int64(1024)
		if asset == "SHA256SUMS" {
			// Text manifest is often ~0.9–1.1 KiB; 1024 rejected valid v0.9.797 sums (1013 B).
			minSz = 64
		}
		if err != nil || st.Size() < minSz {
			return "", fmt.Errorf("%s missing or too small", asset)
		}
		return dest, nil
	}

	assetPath, err := download(nodeAsset)
	if err != nil {
		return false, "prepare download: " + err.Error() + "\n" + log.String()
	}
	sumsPath, err := download("SHA256SUMS")
	if err != nil {
		return false, "prepare refuse without SHA256SUMS: " + err.Error()
	}
	sums, err := os.ReadFile(sumsPath)
	if err != nil {
		return false, "read SHA256SUMS: " + err.Error()
	}
	want := ""
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./") == nodeAsset {
			want = fields[0]
			break
		}
	}
	if len(want) != 64 {
		return false, "SHA256SUMS missing " + nodeAsset
	}
	got, err := fileSHA256HexPath(assetPath)
	if err != nil {
		return false, "hash: " + err.Error()
	}
	if !strings.EqualFold(got, want) {
		return false, fmt.Sprintf("SHA256 mismatch %s got %s want %s", nodeAsset, got, want)
	}
	// Stable name for commit phase.
	stable := filepath.Join(stageRoot, "netductor")
	if err := copyFileDurable(assetPath, stable, 0o755); err != nil {
		return false, "stage netductor: " + err.Error()
	}
	ready := map[string]any{
		"tag":    fullTag,
		"role":   "egress",
		"state":  "ready",
		"sha_ok": true,
		"paths":  map[string]string{"netductor": strings.ToLower(got)},
		"ts":     time.Now().UTC().Format(time.RFC3339),
	}
	jb, _ := json.MarshalIndent(ready, "", "  ")
	tmp := readyFile + ".tmp"
	if err := os.WriteFile(tmp, append(jb, '\n'), 0o600); err != nil {
		return false, "write ready: " + err.Error()
	}
	if err := os.Rename(tmp, readyFile); err != nil {
		return false, "ready rename: " + err.Error()
	}
	log.WriteString("prepare ready tag=" + fullTag + " state=ready sha=" + got[:12] + "…\n")
	return true, log.String()
}

func secondaryUpgrade(tag string) (bool, string) {
	var log strings.Builder
	tag = strings.TrimPrefix(strings.TrimSpace(tag), "v")
	if tag == "" {
		tag = VersionHint()
	}
	if tag == "" {
		tag = version.Release
	}
	tag = strings.TrimPrefix(strings.TrimSpace(tag), "v")
	if tag == "" {
		return false, "upgrade denied: release version is empty"
	}
	for _, r := range tag {
		if (r < '0' || r > '9') && r != '.' {
			return false, "upgrade denied: tag must be a numeric version"
		}
	}
	parts := strings.Split(tag, ".")
	for _, part := range parts {
		if part == "" {
			return false, "upgrade denied: malformed version"
		}
	}
	arch := runtime.GOARCH
	if arch != "amd64" && arch != "arm64" {
		return false, "upgrade denied: unsupported architecture " + arch
	}
	base := "https://github.com/PavelNeyman/netductor/releases/download/v" + tag + "/"
	nodeAsset := "netductor-linux-" + arch
	log.WriteString(fmt.Sprintf("upgrade tag=v%s arch=%s\n", tag, arch))

	// Stage on the destination filesystem so the final rename is atomic.
	stageDir, err := os.MkdirTemp("/usr/local/bin", ".nd-upgrade-*")
	if err != nil {
		return false, "upgrade staging directory: " + err.Error()
	}
	defer os.RemoveAll(stageDir)
	if err := os.Chmod(stageDir, 0o700); err != nil {
		return false, "upgrade staging permissions: " + err.Error()
	}
	download := func(asset string) (string, error) {
		dest := filepath.Join(stageDir, asset)
		url := base + asset
		// Prefer pure Go HTTPS (no curl/wget dependency on minimal images).
		mode := os.FileMode(0)
		if asset != "SHA256SUMS" {
			mode = 0o755
		}
		if err := download.Get(url, dest, download.Options{Timeout: 3 * time.Minute, FileMode: mode}); err == nil {
			log.WriteString("download source=go url=" + url + "\n")
		} else {
			log.WriteString("download go failed: " + err.Error() + "\n")
			cmd := exec.Command("curl", "-fL", "--proto", "=https", "--proto-redir", "=https", "--connect-timeout", "20", "--max-time", "180", "-o", dest, url)
			out, errCurl := cmd.CombinedOutput()
			log.Write(out)
			if errCurl != nil {
				if _, lookErr := exec.LookPath("wget"); lookErr != nil {
					return "", fmt.Errorf("download %s failed: go=%v curl=%v (wget not installed)", asset, err, errCurl)
				}
				cmd = exec.Command("wget", "--https-only", "--timeout=30", "--tries=2", "-O", dest, url)
				out, errW := cmd.CombinedOutput()
				log.Write(out)
				if errW != nil {
					return "", fmt.Errorf("download %s failed: go=%v curl=%v wget=%v", asset, err, errCurl, errW)
				}
			}
		}
		st, err := os.Stat(dest)
		if err != nil {
			return "", fmt.Errorf("stat %s: %w", asset, err)
		}
		if !st.Mode().IsRegular() || st.Size() == 0 {
			return "", fmt.Errorf("invalid %s asset size/type", asset)
		}
		return dest, nil
	}

	// Prefer fleet prepare stage (Phase A) when present — skip network download.
	var assetPath string
	fleetStable := filepath.Join(paths.StateDir(), "stage", "v"+tag, "netductor")
	fleetReady := filepath.Join(paths.StateDir(), "stage", "v"+tag, "ready.json")
	if b, err := os.ReadFile(fleetReady); err == nil {
		var ready struct {
			State string            `json:"state"`
			Paths map[string]string `json:"paths"`
			SHAOK bool              `json:"sha_ok"`
		}
		if json.Unmarshal(b, &ready) == nil && strings.EqualFold(strings.TrimSpace(ready.State), "ready") {
			if st, err := os.Stat(fleetStable); err == nil && st.Mode().IsRegular() && st.Size() > 1024 {
				dest := filepath.Join(stageDir, nodeAsset)
				if err := copyFileDurable(fleetStable, dest, 0o755); err != nil {
					return false, "copy fleet stage: " + err.Error()
				}
				assetPath = dest
				log.WriteString("upgrade source=fleet-stage path=" + fleetStable + "\n")
			}
		}
	}
	fromFleet := assetPath != ""
	if assetPath == "" {
		var err error
		assetPath, err = download(nodeAsset)
		if err != nil {
			return false, err.Error()
		}
		log.WriteString("upgrade source=github\n")
	}
	if st, err := os.Stat(assetPath); err != nil || st.Size() < 1000 {
		return false, "downloaded node binary is missing or too small"
	}
	got, err := fileSHA256HexPath(assetPath)
	if err != nil {
		return false, "hash binary: " + err.Error()
	}
	want := ""
	if fromFleet {
		if b, err := os.ReadFile(fleetReady); err == nil {
			var ready struct {
				Paths map[string]string `json:"paths"`
				SHAOK bool              `json:"sha_ok"`
			}
			if json.Unmarshal(b, &ready) == nil && ready.SHAOK {
				if s := strings.TrimSpace(ready.Paths["netductor"]); len(s) == 64 {
					want = s
					log.WriteString("upgrade sha source=ready.json\n")
				}
			}
		}
		if want == "" {
			if sums, err := os.ReadFile(filepath.Join(paths.StateDir(), "stage", "v"+tag, "SHA256SUMS")); err == nil {
				for _, line := range strings.Split(string(sums), "\n") {
					fields := strings.Fields(line)
					if len(fields) >= 2 && strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./") == nodeAsset {
						want = fields[0]
						log.WriteString("upgrade sha source=stage SHA256SUMS\n")
						break
					}
				}
			}
		}
	}
	if want == "" {
		sumsPath, err := download("SHA256SUMS")
		if err != nil {
			return false, "refuse upgrade without SHA256SUMS: " + err.Error()
		}
		sums, err := os.ReadFile(sumsPath)
		if err != nil {
			return false, "read SHA256SUMS: " + err.Error()
		}
		for _, line := range strings.Split(string(sums), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./") == nodeAsset {
				want = fields[0]
				break
			}
		}
		log.WriteString("upgrade sha source=github SHA256SUMS\n")
	}
	if len(want) != 64 {
		return false, "no valid checksum for " + nodeAsset
	}
	if _, err := hex.DecodeString(want); err != nil {
		return false, "invalid checksum for " + nodeAsset
	}
	if !strings.EqualFold(got, want) {
		return false, fmt.Sprintf("SHA256 mismatch for %s: got %s want %s", nodeAsset, got, want)
	}

	dest := "/usr/local/bin/netductor"
	info, err := os.Lstat(dest)
	if err != nil {
		return false, "inspect current binary: " + err.Error()
	}
	if !info.Mode().IsRegular() {
		return false, "refuse upgrade: current binary is not a regular file"
	}
	backup := "/var/lib/netductor/netductor.bin.prev"
	oldVersion, oldVersionErr := os.ReadFile("/etc/netductor/VERSION")
	oldVersionExists := oldVersionErr == nil
	if oldVersionErr != nil && !os.IsNotExist(oldVersionErr) {
		return false, "read previous VERSION: " + oldVersionErr.Error()
	}
	if err := os.MkdirAll(filepath.Dir(backup), 0o700); err != nil {
		return false, "create backup directory: " + err.Error()
	}
	if err := copyFileDurable(dest, backup, 0o755); err != nil {
		return false, "backup current binary: " + err.Error()
	}
	restorePrevious := func(reason string) (bool, string) {
		if err := copyFileDurable(backup, dest, 0o755); err != nil {
			return false, reason + "; CRITICAL: previous binary restore failed: " + err.Error()
		}
		if oldVersionExists {
			if err := writeFileDurable("/etc/netductor/VERSION", oldVersion, 0o644); err != nil {
				return false, reason + "; previous binary restored but VERSION restore failed: " + err.Error()
			}
		} else {
			if err := os.Remove("/etc/netductor/VERSION"); err != nil && !os.IsNotExist(err) {
				return false, reason + "; previous binary restored but VERSION cleanup failed: " + err.Error()
			}
			if err := syncDir("/etc/netductor"); err != nil {
				return false, reason + "; previous binary restored but VERSION directory sync failed: " + err.Error()
			}
		}
		if out, err := exec.Command(dest, "firewall", "apply", "secondary").CombinedOutput(); err != nil {
			reason += fmt.Sprintf("; previous firewall reapply failed: %v %s", err, strings.TrimSpace(string(out)))
		}
		if out, err := exec.Command(dest, "stack", "watchdog-install").CombinedOutput(); err != nil {
			reason += fmt.Sprintf("; previous watchdog restore failed: %v %s", err, strings.TrimSpace(string(out)))
		}
		if out, err := exec.Command("systemctl", "restart", "sing-box").CombinedOutput(); err != nil {
			reason += fmt.Sprintf("; previous sing-box restart failed: %v %s", err, strings.TrimSpace(string(out)))
		}
		return false, reason + "; previous binary restored"
	}
	if err := os.Chmod(assetPath, 0o755); err != nil {
		return false, "chmod staged binary: " + err.Error()
	}
	if err := syncFile(assetPath); err != nil {
		return false, "sync staged binary: " + err.Error()
	}
	if err := os.Rename(assetPath, dest); err != nil {
		return false, "atomic binary replace: " + err.Error()
	}
	if err := syncDir("/usr/local/bin"); err != nil {
		return restorePrevious("sync binary directory failed: " + err.Error())
	}
	versionOut, versionErr := exec.Command(dest, "version").CombinedOutput()
	if versionErr != nil || !strings.Contains(string(versionOut), "netductor "+tag+" (node)") {
		return restorePrevious(fmt.Sprintf("new binary validation failed (%v; output=%s)", versionErr, strings.TrimSpace(string(versionOut))))
	}
	if err := writeFileDurable("/etc/netductor/VERSION", []byte(tag+"\n"), 0o644); err != nil {
		return restorePrevious("write VERSION failed: " + err.Error())
	}
	log.WriteString("binary checksum verified; atomic replacement and version probe passed\n")
	if out, err := exec.Command(dest, "firewall", "apply", "secondary").CombinedOutput(); err != nil {
		return restorePrevious(fmt.Sprintf("firewall apply failed: %v %s", err, strings.TrimSpace(string(out))))
	}
	log.WriteString("firewall apply secondary ok\n")
	if out, err := exec.Command(dest, "stack", "watchdog-install").CombinedOutput(); err != nil {
		return restorePrevious(fmt.Sprintf("watchdog-install failed: %v %s", err, strings.TrimSpace(string(out))))
	}
	log.WriteString("watchdog-install ok\n")
	if out, err := exec.Command("systemctl", "restart", "sing-box").CombinedOutput(); err != nil {
		return restorePrevious(fmt.Sprintf("sing-box restart failed: %v %s", err, strings.TrimSpace(string(out))))
	}
	log.WriteString("sing-box restart ok\n")
	// Pin plane after ND binary live: align sing-box to code pin.
	beforeSB := ""
	if vout, err := exec.Command("/usr/local/bin/sing-box", "version").CombinedOutput(); err == nil {
		beforeSB = strings.TrimSpace(string(vout))
	}
	if out, err := exec.Command(dest, "install", "singbox-bin").CombinedOutput(); err != nil {
		log.WriteString("sing-box pin warn: " + strings.TrimSpace(string(out)) + " " + err.Error() + "\n")
	} else {
		log.Write(out)
		log.WriteString("sing-box pin ok\n")
		afterSB := ""
		if vout, err := exec.Command("/usr/local/bin/sing-box", "version").CombinedOutput(); err == nil {
			afterSB = strings.TrimSpace(string(vout))
		}
		_ = exec.Command("/usr/local/bin/sing-box", "check", "-c", "/usr/local/etc/sing-box/config.json").Run()
		// Skip extra restart when pin was no-op (already at pin after post-upgrade restart).
		if afterSB != "" && afterSB != beforeSB {
			_ = exec.Command("systemctl", "restart", "sing-box").Run()
			log.WriteString("sing-box restarted after pin version change\n")
		} else {
			log.WriteString("sing-box pin: version unchanged — skip extra restart\n")
		}
		_ = integrity.UpdateFileHashes([]string{"/usr/local/bin/sing-box"})
	}
	// Drop fleet stage for this tag (prepare artifacts no longer needed).
	_ = os.RemoveAll(filepath.Join(paths.StateDir(), "stage", "v"+tag))
	// Report command completion to core before restarting this agent process.
	go func() {
		time.Sleep(5 * time.Second)
		if out, err := exec.Command("systemctl", "restart", "netductor-secondary-agent").CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "secondary upgrade: agent restart failed: %v: %s\n", err, strings.TrimSpace(string(out)))
		}
	}()
	log.WriteString("DONE v" + tag + " (node binary; unit=netductor-secondary-agent)\n")
	return true, log.String()
}

func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func syncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func copyFileDurable(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".netductor-copy-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	return syncDir(filepath.Dir(dst))
}

func writeFileDurable(dst string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".netductor-write-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	n, err := tmp.Write(data)
	if err != nil {
		_ = tmp.Close()
		return err
	}
	if n != len(data) {
		_ = tmp.Close()
		return io.ErrShortWrite
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	return syncDir(filepath.Dir(dst))
}
func secondaryBackupLocal() (string, error) {
	// prefer CLI if present (same binary often)
	out, err := exec.Command("/usr/local/bin/netductor", "backup", "secondary-local").CombinedOutput()
	if err == nil {
		return strings.TrimSpace(string(out)), nil
	}
	return "", fmt.Errorf("backup secondary-local: %w (%s)", err, strings.TrimSpace(string(out)))
}

func secondaryMTLSRefresh() (bool, string) {
	tok := strings.TrimSpace(readSecret("secondary_agent_token"))
	core := strings.TrimSpace(readSecret("secondary_core_url"))
	if tok == "" || core == "" {
		return false, "missing secondary_agent_token or secondary_core_url"
	}
	core = strings.TrimRight(core, "/")
	tlsCfg, err := mtls.ClientTLSConfig()
	if err != nil {
		return false, "mtls client material missing — re-seed from primary deploy/secondary pack: " + err.Error()
	}
	client := &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{TLSClientConfig: tlsCfg}}
	req, err := http.NewRequest(http.MethodGet, core+"/api/secondary/agent/mtls/material", nil)
	if err != nil {
		return false, err.Error()
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := client.Do(req)
	if err != nil {
		return false, err.Error()
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return false, "read mTLS material response: " + err.Error()
	}
	if resp.StatusCode >= 300 {
		return false, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	var mat struct {
		CA     string `json:"ca_pem"`
		Cert   string `json:"cert_pem"`
		Key    string `json:"key_pem"`
		NodeID string `json:"node_id"`
	}
	if err := json.Unmarshal(body, &mat); err != nil {
		return false, "bad material json: " + err.Error()
	}
	if err := validateSecondaryMTLSMaterial(mat.NodeID, mat.CA, mat.Cert, mat.Key); err != nil {
		return false, "rejected mTLS material: " + err.Error()
	}
	if err := installSecondaryMTLSMaterial(mat.CA, mat.Cert, mat.Key); err != nil {
		return false, "install mTLS material: " + err.Error()
	}
	go func() {
		time.Sleep(2 * time.Second)
		if err := exec.Command("systemctl", "restart", "netductor-secondary-agent").Run(); err != nil {
			fmt.Fprintf(os.Stderr, "mTLS refresh agent restart failed: %v\n", err)
		}
	}()
	return true, "mTLS material validated and installed; waiting for new TLS heartbeat"
}

func validateSecondaryMTLSMaterial(nodeID, caPEM, certPEM, keyPEM string) error {
	if strings.TrimSpace(nodeID) == "" || strings.TrimSpace(caPEM) == "" || strings.TrimSpace(certPEM) == "" || strings.TrimSpace(keyPEM) == "" {
		return fmt.Errorf("node ID, CA, certificate, and key are required")
	}
	pair, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		return fmt.Errorf("certificate/key pair: %w", err)
	}
	if len(pair.Certificate) == 0 {
		return fmt.Errorf("client certificate is empty")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return fmt.Errorf("parse client certificate: %w", err)
	}
	if leaf.Subject.CommonName != "netductor-agent-"+nodeID {
		return fmt.Errorf("client certificate identity does not match node ID")
	}
	roots := x509.NewCertPool()
	if ok := roots.AppendCertsFromPEM([]byte(caPEM)); !ok {
		return fmt.Errorf("CA bundle contains no valid certificates")
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return fmt.Errorf("client certificate chain: %w", err)
	}
	return nil
}

func installSecondaryMTLSMaterial(caPEM, certPEM, keyPEM string) error {
	dir := mtls.Dir()
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(parent, ".mtls-staging-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	for name, data := range map[string]string{
		mtls.CACertFile: caPEM, mtls.ClientCertFile: certPEM, mtls.ClientKeyFile: keyPEM,
	} {
		if err := writeFileDurable(filepath.Join(staging, name), []byte(data), 0o600); err != nil {
			return fmt.Errorf("write staged %s: %w", name, err)
		}
	}
	// Preserve any other files owned by the mTLS directory (for example
	// server material or future metadata) while replacing only the client set.
	copySource := dir
	if _, err := os.Lstat(copySource); os.IsNotExist(err) {
		copySource = dir + ".rollover-old"
	}
	if err := copyMTLSDirectoryExtras(copySource, staging); err != nil {
		return fmt.Errorf("preserve existing mTLS directory contents: %w", err)
	}
	if err := syncDir(staging); err != nil {
		return fmt.Errorf("sync staged mTLS directory: %w", err)
	}
	backup := dir + ".rollover-old"
	_, currentErr := os.Lstat(dir)
	backupInfo, backupErr := os.Lstat(backup)
	if backupErr == nil && (backupInfo.Mode()&os.ModeSymlink != 0 || !backupInfo.IsDir()) {
		return fmt.Errorf("previous mTLS backup is not a real directory")
	}
	if backupErr == nil && os.IsNotExist(currentErr) {
		// Recover a crash after moving the active directory aside but before
		// activating the staged directory.
		if err := os.Rename(backup, dir); err != nil {
			return fmt.Errorf("recover previous mTLS directory: %w", err)
		}
		currentErr = nil
	} else if backupErr != nil && !os.IsNotExist(backupErr) {
		return fmt.Errorf("inspect previous mTLS backup: %w", backupErr)
	} else if backupErr == nil && currentErr == nil {
		// The material endpoint authenticated this request with the active
		// identity, so a backup from a completed prior refresh is stale.
		if err := os.RemoveAll(backup); err != nil {
			return fmt.Errorf("remove stale mTLS backup: %w", err)
		}
	}
	hadCurrent := false
	if currentErr == nil {
		if err := os.Rename(dir, backup); err != nil {
			return fmt.Errorf("stage current mTLS directory: %w", err)
		}
		hadCurrent = true
	} else if !os.IsNotExist(currentErr) {
		return fmt.Errorf("inspect current mTLS directory: %w", currentErr)
	}
	if err := os.Rename(staging, dir); err != nil {
		if hadCurrent {
			_ = os.Rename(backup, dir)
		}
		return fmt.Errorf("activate staged mTLS directory: %w", err)
	}
	if err := syncDir(parent); err != nil {
		_ = os.RemoveAll(dir)
		if hadCurrent {
			_ = os.Rename(backup, dir)
		}
		return fmt.Errorf("sync mTLS parent directory: %w", err)
	}
	return nil
}

func copyMTLSDirectoryExtras(source, destination string) error {
	return copyMTLSDirectoryExtrasLevel(source, destination, true)
}

func copyMTLSDirectoryExtrasLevel(source, destination string, root bool) error {
	info, err := os.Lstat(source)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("mTLS source is not a real directory: %s", source)
	}
	entries, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if root && (name == mtls.CACertFile || name == mtls.ClientCertFile || name == mtls.ClientKeyFile) {
			continue
		}
		src := filepath.Join(source, name)
		dst := filepath.Join(destination, name)
		info, err := os.Lstat(src)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink in mTLS directory: %s", name)
		}
		if info.IsDir() {
			if err := os.Mkdir(dst, 0o700); err != nil && !os.IsExist(err) {
				return err
			}
			if err := copyMTLSDirectoryExtrasLevel(src, dst, false); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("refusing non-regular mTLS entry: %s", name)
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		if err := writeFileDurable(dst, data, info.Mode().Perm()); err != nil {
			return err
		}
	}
	return nil
}

func restorePreviousMTLSMaterial() bool {
	dir := mtls.Dir()
	backup := dir + ".rollover-old"
	backupInfo, err := os.Lstat(backup)
	if err != nil || backupInfo.Mode()&os.ModeSymlink != 0 || !backupInfo.IsDir() {
		return false
	}
	failed := dir + ".rollover-failed"
	_ = os.RemoveAll(failed)
	if _, err := os.Stat(dir); err == nil {
		if err := os.Rename(dir, failed); err != nil {
			return false
		}
	}
	if err := os.Rename(backup, dir); err != nil {
		_ = os.Rename(failed, dir)
		return false
	}
	_ = os.RemoveAll(failed)
	_ = syncDir(filepath.Dir(dir))
	return true
}

func cleanupPreviousMTLSMaterial() {
	_ = os.RemoveAll(mtls.Dir() + ".rollover-old")
}

func secondaryBackupPull() (bool, string) {
	tok := ""
	core := ""
	if b, err := os.ReadFile("/etc/netductor/secrets/secondary_agent_token"); err == nil {
		tok = strings.TrimSpace(string(b))
	}
	if b, err := os.ReadFile("/etc/netductor/secrets/secondary_core_url"); err == nil {
		core = strings.TrimSpace(string(b))
	}
	if tok == "" || core == "" {
		return false, "missing secondary_agent_token or secondary_core_url"
	}
	core = strings.TrimRight(core, "/")
	tlsCfg, err := mtls.ClientTLSConfig()
	if err != nil {
		return false, "mtls client material missing/unreadable (need secrets/mtls ca+client cert+key): " + err.Error()
	}
	client := &http.Client{
		Timeout: 10 * time.Minute,
		Transport: &http.Transport{TLSClientConfig: tlsCfg},
	}
	url := core + "/api/secondary/agent/backup/latest"
	var lastErr string
	const maxAttempts = 8
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		ok, msg := secondaryBackupPullOnce(client, url, tok, core)
		if ok {
			return true, msg
		}
		lastErr = msg
		// Primary API restart / EOF during stack apply — backoff and retry whole transfer
		low := strings.ToLower(msg)
		transient := strings.Contains(low, "eof") || strings.Contains(low, "reset") ||
			strings.Contains(low, "connection refused") || strings.Contains(low, "timeout") ||
			strings.Contains(low, "broken pipe") || strings.Contains(low, "http 5")
		if !transient && attempt >= 3 {
			break
		}
		time.Sleep(time.Duration(attempt*2) * time.Second)
	}
	return false, fmt.Sprintf("after %d attempts: %s", maxAttempts, lastErr)
}

func secondaryBackupPullOnce(client *http.Client, url, tok, core string) (bool, string) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return false, err.Error()
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := client.Do(req)
	if err != nil {
		return false, err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return false, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(b))
	}
	name := resp.Header.Get("X-Netductor-Backup-Name")
	if name == "" {
		name = "netductor-latest.ndenc"
	}
	name = filepath.Base(name)
	if name == "." || name == ".." || name == "" {
		name = "netductor-latest.ndenc"
	}
	if !strings.HasSuffix(strings.ToLower(name), ".ndenc") && !strings.HasSuffix(strings.ToLower(name), ".tar.gz") {
		name = name + ".ndenc"
	}
	dir := "/var/lib/netductor/backups/peers/core"
	_ = os.MkdirAll(dir, 0o700)
	outPath := filepath.Join(dir, name)
	tmp, err := os.CreateTemp(dir, ".backup-pull-*")
	if err != nil {
		return false, err.Error()
	}
	tmpName := tmp.Name()
	const maxBackup = 512 << 20
	ncopy, err := io.Copy(tmp, io.LimitReader(resp.Body, maxBackup+1))
	cerr := tmp.Close()
	if err == nil && ncopy > maxBackup {
		_ = os.Remove(tmpName)
		return false, fmt.Sprintf("backup too large (>%d bytes)", maxBackup)
	}
	if err != nil {
		_ = os.Remove(tmpName)
		return false, err.Error()
	}
	if cerr != nil {
		_ = os.Remove(tmpName)
		return false, cerr.Error()
	}
	if st, e := os.Stat(tmpName); e != nil || st.Size() == 0 {
		_ = os.Remove(tmpName)
		return false, "empty backup download"
	}
	wantSHA := strings.ToLower(strings.TrimSpace(resp.Header.Get("X-Netductor-Backup-SHA256")))
	if len(wantSHA) != 64 {
		_ = os.Remove(tmpName)
		return false, "missing or invalid X-Netductor-Backup-SHA256 (need primary with SHA headers)"
	}
	gotSHA, herr := fileSHA256HexPath(tmpName)
	if herr != nil {
		_ = os.Remove(tmpName)
		return false, "hash download: " + herr.Error()
	}
	if !strings.EqualFold(gotSHA, wantSHA) {
		_ = os.Remove(tmpName)
		return false, fmt.Sprintf("backup SHA mismatch got=%s want=%s", gotSHA, wantSHA)
	}
	wantSize := strings.TrimSpace(resp.Header.Get("X-Netductor-Backup-Size"))
	if wantSize == "" {
		_ = os.Remove(tmpName)
		return false, "missing X-Netductor-Backup-Size"
	}
	if st, e := os.Stat(tmpName); e == nil {
		if fmt.Sprintf("%d", st.Size()) != wantSize {
			_ = os.Remove(tmpName)
			return false, fmt.Sprintf("backup size mismatch got=%d want=%s", st.Size(), wantSize)
		}
	}
	if err := os.Rename(tmpName, outPath); err != nil {
		_ = os.Remove(tmpName)
		return false, err.Error()
	}
	_ = os.WriteFile(outPath+".sha256", []byte(gotSHA+"  "+filepath.Base(outPath)+"\n"), 0o644)
	// key sidecar — required for restore; pull is not OK without it
	req2, err := http.NewRequest(http.MethodGet, core+"/api/secondary/agent/backup/key", nil)
	if err != nil {
		_ = os.Remove(outPath)
		return false, "backup key request: " + err.Error()
	}
	req2.Header.Set("Authorization", "Bearer "+tok)
	resp2, err := client.Do(req2)
	if err != nil {
		_ = os.Remove(outPath)
		return false, "backup key fetch: " + err.Error()
	}
	kb, rerr := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if rerr != nil {
		_ = os.Remove(outPath)
		return false, "backup key read: " + rerr.Error()
	}
	if resp2.StatusCode != 200 || len(strings.TrimSpace(string(kb))) < 8 {
		_ = os.Remove(outPath)
		return false, fmt.Sprintf("backup key missing or short (HTTP %d, %d bytes) — offsite not restore-ready", resp2.StatusCode, len(kb))
	}
	if err := os.WriteFile(filepath.Join(dir, "BACKUP_KEY.txt"), kb, 0o600); err != nil {
		_ = os.Remove(outPath)
		return false, "write BACKUP_KEY: " + err.Error()
	}
	if comps := resp.Header.Get("X-Netductor-Components"); comps != "" {
		_ = os.WriteFile(filepath.Join(dir, "COMPONENTS.txt"), []byte(strings.ReplaceAll(comps, ",", "\n")+"\n"), 0o644)
	}
	prunePeerArchives(dir, 14)
	return true, "stored " + outPath + " key=ok sha=" + gotSHA
}

func prunePeerArchives(dir string, keep int) {
	if keep < 1 {
		keep = 1
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if strings.HasSuffix(n, ".ndenc") || strings.HasSuffix(n, ".tar.gz") {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	if len(names) <= keep {
		return
	}
	for _, n := range names[:len(names)-keep] {
		_ = os.Remove(filepath.Join(dir, n))
	}
}

func applyFailoverPolicy(raw json.RawMessage) error {
	dir := "/etc/netductor/svc-paths"
	_ = os.MkdirAll(dir, 0o755)
	path := dir + "/failover-policy.json"
	// pretty-print stable
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return os.WriteFile(path, raw, 0o644)
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func readRecoveryFingerprint() string {
	for _, p := range []string{
		"/etc/netductor/secrets/recovery.fp",
		filepath.Join(paths.EtcDir(), "secrets", "recovery.fp"),
	} {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		s := strings.TrimSpace(string(b))
		if s != "" {
			return s
		}
	}
	return ""
}

func fileSHA256HexPath(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// coreEndpointList builds control bases for secondary agent (Phase 3 prep).
// Order: primary coreBase, then NETDUCTOR_CORE_SERVERS / CORE_SERVERS comma list.
func coreEndpointList(coreBase string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		s = strings.TrimRight(strings.TrimSpace(s), "/")
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	add(coreBase)
	for _, envK := range []string{"NETDUCTOR_CORE_SERVERS", "CORE_SERVERS"} {
		if v := strings.TrimSpace(os.Getenv(envK)); v != "" {
			for _, p := range strings.Split(v, ",") {
				add(p)
			}
		}
	}
	return out
}
