package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/PavelNeyman/netductor/internal/cli18n"

	"github.com/PavelNeyman/netductor/internal/install"
	"github.com/PavelNeyman/netductor/internal/migrate"
	"github.com/PavelNeyman/netductor/internal/mtls"
	"github.com/PavelNeyman/netductor/internal/nodes"
	"github.com/PavelNeyman/netductor/internal/paths"
	"github.com/PavelNeyman/netductor/internal/secondary"
	"github.com/PavelNeyman/netductor/internal/vpn"
)

func runSecondary(args []string) {
	o := parseCLIOpts(args)
	if len(o.Rest) < 1 || o.Help {
		fmt.Fprintln(os.Stderr, cli18n.T("secondary.usage"))
		fmt.Fprintln(os.Stderr, "flags: --json (status); --dry-run (mutations: remove/prune/join/export/region/prefer)")
		os.Exit(2)
	}
	args = o.Rest
	switch args[0] {
	case "export":
		if refuseIfDryRun(o, "secondary export") {
			return
		}
		out := "bundle.json"
		sni := vpn.DefaultRealitySNI
		for i := 1; i < len(args); i++ {
			switch args[i] {
			case "-o", "--output":
				if i+1 < len(args) {
					i++
					out = args[i]
				}
			case "--sni":
				if i+1 < len(args) {
					i++
					sni = args[i]
				}
			}
		}
		b, err := vpn.ExportSecondaryBundle(sni)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		id, tok, err := secondary.IssueToken("secondary")
		if err != nil {
			fmt.Fprintln(os.Stderr, "issue secondary agent credentials:", err)
			os.Exit(1)
		}
		b.AgentID = id
		b.AgentToken = tok
		b.CoreAgentURL = "https://" + b.CoreIP + ":" + mtls.AgentTLSPort
		raw, err := json.MarshalIndent(b, "", "  ")
		if err != nil {
			fmt.Fprintln(os.Stderr, "encode secondary bundle:", err)
			os.Exit(1)
		}
		if err := os.WriteFile(out, append(raw, '\n'), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("wrote", out)
		fmt.Println("Copy to RU VPS and run: netductor secondary join", out)
		fmt.Println("uplink user:", vpn.RelayUplinkName, "uuid="+b.UplinkUUID)
	case "join":
		if refuseIfDryRun(o, "secondary join") {
			return
		}
		path := "bundle.json"
		if len(args) > 1 {
			path = args[1]
		}
		if err := install.InstallRelay(path); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "links":
		dir := filepath.Join(paths.SecondaryDir(), "clients")
		ents, err := os.ReadDir(dir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "no secondary client links — run join on RU VPS first")
			os.Exit(1)
		}
		for _, e := range ents {
			if e.IsDir() {
				continue
			}
			b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
			fmt.Printf("## %s\n%s\n", e.Name(), string(b))
		}
	case "prune":
		if refuseIfDryRun(o, "secondary prune") {
			return
		}
		n, err := secondary.PruneDuplicates()
		if err != nil {
			fmt.Fprintln(os.Stderr, "prune secondary duplicates:", err)
			os.Exit(1)
		}
		s, err := secondary.PruneStale(10 * time.Minute)
		if err != nil {
			fmt.Fprintf(os.Stderr, "duplicates_removed=%d; prune stale secondaries: %v\n", n, err)
			os.Exit(1)
		}
		fmt.Printf("duplicates_removed=%d stale_removed=%d\n", n, s)
		nodes.MarkStaleRelays(180)
		if list, err := nodes.List(); err == nil {
			for _, n := range list {
				if n.Role == "secondary" && n.Status == "offline" && n.PublicIP == "" {
					_ = nodes.Delete(n.ID)
				}
			}
		}
	case "remove":
		if refuseIfDryRun(o, "secondary remove") {
			return
		}
		if len(args) < 2 {
			os.Exit(2)
		}
		if err := secondary.RemoveDevice(args[1]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		_ = nodes.Delete(args[1])
		fmt.Println("removed", args[1])
	case "local-status", "thin-status":
		st := secondary.CollectLocalStatus()
		if o.JSON {
			b, _ := json.MarshalIndent(st, "", "  ")
			fmt.Println(string(b))
			return
		}
		fmt.Printf("role=%s host=%s ver=%s ip=%s sb=%v uplink=%v agent=%s\n",
			st.Role, st.Hostname, st.Version, st.PublicIP, st.SingBoxOK, st.UplinkOK, st.AgentUnit)
		fmt.Println("hint: curl -sS http://127.0.0.1:8791/status  # while secondary agent runs")
	case "agent":
		if os.Getenv("NETDUCTOR_SKIP_MIGRATE") != "1" {
			if _, merr := migrate.RunAll(context.Background()); merr != nil {
				fmt.Fprintln(os.Stderr, "startup migrate:", merr)
				os.Exit(1)
			}
		}
		tok := paths.ReadSecret("secondary_agent_token")
		url := paths.ReadSecret("secondary_core_url")
		if len(args) > 1 && args[1] != "" {
			// optional overrides
		}
		if tok == "" || url == "" {
			fmt.Fprintln(os.Stderr, "missing secondary_agent_token or secondary_core_url")
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "secondary agent →", url)
		secondary.AgentLoop(url, tok, 30*time.Second)
	case "provision":
		host, user, pass, sni, opPub, sshKey := "", "root", "", "", "", ""
		port := 22
		for i := 1; i < len(args); i++ {
			a := args[i]
			switch {
			case a == "--host" && i+1 < len(args):
				i++
				host = args[i]
			case a == "--user" && i+1 < len(args):
				i++
				user = args[i]
			case a == "--password" && i+1 < len(args):
				i++
				pass = args[i]
			case a == "--port" && i+1 < len(args):
				i++
				fmt.Sscanf(args[i], "%d", &port)
			case a == "--sni" && i+1 < len(args):
				i++
				sni = args[i]
			case a == "--operator-pubkey" && i+1 < len(args):
				i++
				opPub = args[i]
			case a == "--ssh-key" && i+1 < len(args):
				i++
				sshKey = args[i]
			}
		}
		if pass == "" {
			pass = os.Getenv("NETDUCTOR_SSH_PASSWORD")
		}
		if sshKey == "" {
			sshKey = os.Getenv("NETDUCTOR_SSH_KEY")
		}
		if pass == "" {
			pass = strings.TrimSpace(os.Getenv("NETDUCTOR_SSH_PASSWORD"))
		}
		if sshKey == "" {
			sshKey = strings.TrimSpace(os.Getenv("NETDUCTOR_SSH_KEY"))
		}
		if host == "" || (pass == "" && sshKey == "") {
			fmt.Fprintln(os.Stderr, "required: --host and (--password|NETDUCTOR_SSH_PASSWORD or --ssh-key|NETDUCTOR_SSH_KEY)")
			os.Exit(2)
		}
		// Reinstall always changes SSH host key — clear TOFU + OpenSSH known_hosts before dial.
		_ = secondary.ForgetSSHHost(host)
		_ = execLocal("ssh-keygen", "-f", "/root/.ssh/known_hosts", "-R", host)
		sni = vpn.ResolveSecondarySNI(sni, host)
		fmt.Fprintln(os.Stderr, "provision SNI:", sni)
		b, err := vpn.ExportSecondaryBundle(sni)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := mtls.EnsureAll(os.Getenv("NETDUCTOR_PUBLIC_IP")); err != nil {
			fmt.Fprintln(os.Stderr, "mtls.EnsureAll:", err)
			os.Exit(1)
		}
		id, tok, err := secondary.IssueToken("secondary")
		if err != nil {
			fmt.Fprintln(os.Stderr, "issue secondary agent credentials:", err)
			os.Exit(1)
		}
		b.AgentID = id
		b.AgentToken = tok
		b.CoreAgentURL = "https://" + b.CoreIP + ":" + mtls.AgentTLSPort
		// Pre-clean only after credentials have been durably issued. A failed
		// issuance must not remove the previously registered secondary.
		if _, err := secondary.RemoveByPublicIP(host, ""); err != nil {
			fmt.Fprintln(os.Stderr, "remove previous secondary registry entries:", err)
			os.Exit(1)
		}
		var mtlsCA, mtlsCert, mtlsKey []byte
		if ca, cert, key, err := mtls.EnsureClientFor(id); err != nil {
			fmt.Fprintln(os.Stderr, "mtls EnsureClientFor:", err)
		} else {
			mtlsCA, mtlsCert, mtlsKey = ca, cert, key
		}
		raw, _ := json.MarshalIndent(b, "", "  ")
		res, err := secondary.ProvisionFromCore(secondary.ProvisionIn{
			Host: host, Port: port, User: user, Password: pass, SSHPrivateKey: sshKey, SNI: sni, OperatorPubKey: opPub,
			MTLSCA: mtlsCA, MTLSCert: mtlsCert, MTLSKey: mtlsKey,
		}, string(raw))
		if res != nil {
			fmt.Println(res.Log)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		postProvisionSecondary(host, sni)
		fmt.Println("provisioned", host)
	case "prepare-pack":
		// Control-plane only: issue token + mTLS + VPN bundle. No SSH to secondary.
		// Operator machine applies the pack via `deploy secondary` (Mac → secondary SSH).
		sni := ""
		name := "secondary"
		for i := 1; i < len(args); i++ {
			switch args[i] {
			case "--sni":
				if i+1 < len(args) {
					i++
					sni = args[i]
				}
			case "--name":
				if i+1 < len(args) {
					i++
					name = args[i]
				}
			}
		}
		sni = vpn.ResolveSecondarySNI(sni, "")
		if err := mtls.EnsureAll(os.Getenv("NETDUCTOR_PUBLIC_IP")); err != nil {
			fmt.Fprintln(os.Stderr, "mtls.EnsureAll:", err)
			os.Exit(1)
		}
		b, err := vpn.ExportSecondaryBundle(sni)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		id, tok, err := secondary.IssueToken(name)
		if err != nil {
			fmt.Fprintln(os.Stderr, "IssueToken:", err)
			os.Exit(1)
		}
		b.AgentID = id
		b.AgentToken = tok
		b.CoreAgentURL = "https://" + b.CoreIP + ":" + mtls.AgentTLSPort
		var mtlsCA, mtlsCert, mtlsKey []byte
		if ca, cert, key, err := mtls.EnsureClientFor(id); err != nil {
			fmt.Fprintln(os.Stderr, "mtls EnsureClientFor:", err)
			os.Exit(1)
		} else {
			mtlsCA, mtlsCert, mtlsKey = ca, cert, key
		}
		pack := map[string]any{
			"schema_version":    1,
			"min_agent_version": b.MinAgentVersion,
			"bundle":            b,
			"agent_id":          id,
			"agent_token":       tok,
			"core_url":          b.CoreAgentURL,
			"mtls_ca_b64":       base64.StdEncoding.EncodeToString(mtlsCA),
			"mtls_cert_b64":     base64.StdEncoding.EncodeToString(mtlsCert),
			"mtls_key_b64":      base64.StdEncoding.EncodeToString(mtlsKey),
			"sni":               sni,
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(pack)

	case "device":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, cli18n.T("secondary.usage"))
			os.Exit(2)
		}
		devs, err := secondary.ListE()
		if err != nil {
			fmt.Fprintln(os.Stderr, "load secondary registry:", err)
			os.Exit(1)
		}
		for _, d := range devs {
			if d.ID != args[1] {
				continue
			}
			on := "offline"
			if secondary.Online(d, 2*time.Minute) {
				on = "online"
			}
			fmt.Println("status:", on)
			if d.Version != "" {
				fmt.Println("version:", d.Version)
			}
			fmt.Printf("sb_ok=%v sb_ver=%s cpu=%g mem_used=%d mem_total=%d load=%g\n", d.SingBoxOK, d.SingBoxVer, d.CPUPercent, d.MemUsedMB, d.MemTotalMB, d.Load1)
			if len(d.PendingCmds) > 0 {
				fmt.Println("pending:", d.PendingCmds)
			}
			if d.LastCmd != "" {
				ok := "fail"
				if d.LastCmdOK {
					ok = "ok"
				}
				fmt.Println("last_cmd:", d.LastCmd, ok, d.LastCmdAt.Format(time.RFC3339))
				if d.LastCmdLog != "" {
					log := d.LastCmdLog
					if len(log) > 1500 {
						log = log[len(log)-1500:]
					}
					fmt.Println(log)
				}
			}
			return
		}
		fmt.Println("not found")
	case "cmd":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, cli18n.T("secondary.usage"))
			os.Exit(2)
		}
		if err := secondary.EnqueueCmd(args[1], args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("queued", args[2], "for", args[1])
	case "sync":
		ver, err := secondary.BumpConfigVer()
		if err != nil {
			fmt.Fprintln(os.Stderr, "sync secondary config version:", err)
			os.Exit(1)
		}
		fmt.Println("config_ver", ver)
		fmt.Println(cli18n.T("secondary.pull_hint"))
	case "exit":
		if len(args) < 2 || args[1] == "status" {
			enabled, err := secondary.ExitEnabledE()
			if err != nil {
				fmt.Fprintln(os.Stderr, "read secondary exit state:", err)
				os.Exit(1)
			}
			fmt.Println("exit_enabled", enabled)
			return
		}
		on := args[1] == "on" || args[1] == "1" || args[1] == "true"
		if args[1] == "off" || args[1] == "0" || args[1] == "false" {
			on = false
		} else if args[1] != "on" && args[1] != "1" && args[1] != "true" {
			fmt.Fprintln(os.Stderr, cli18n.T("secondary.usage"))
			os.Exit(2)
		}
		if err := secondary.SetExitEnabled(on); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		_ = vpn.ApplyConfig()
		fmt.Println("exit_enabled", on)
		fmt.Println("sing-box re-applied on core; relays will sync on next agent poll")
	case "prefer":
		if refuseIfDryRun(o, "secondary prefer") {
			return
		}
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: netductor secondary prefer <ip|clear>")
			fmt.Fprintln(os.Stderr, "  orders /sub profiles (preferred first); does not promote peer")
			os.Exit(2)
		}
		ip := strings.TrimSpace(args[1])
		if ip == "clear" || ip == "-" || ip == "none" {
			ip = ""
		}
		if err := vpn.SetPreferredSecondaryIP(ip); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if ip == "" {
			fmt.Println("preferred_secondary_ip cleared")
		} else {
			fmt.Println("preferred_secondary_ip", ip)
		}
	case "region":
		if refuseIfDryRun(o, "secondary region") {
			return
		}
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: netductor secondary region <id> <ru-msk|fi-hel|…> (or legacy ru|eu)")
			os.Exit(2)
		}
		if err := secondary.SetRegion(args[1], args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("region %s → %s\n", args[1], strings.ToLower(args[2]))
	case "status":
		if _, err := secondary.PruneDuplicates(); err != nil {
			fmt.Fprintln(os.Stderr, "warning: cannot prune duplicate secondary records:", err)
		}
		devs, err := secondary.ListE()
		if err != nil {
			fmt.Fprintln(os.Stderr, "load secondary registry:", err)
			os.Exit(1)
		}
		if o.JSON {
			type row struct {
				ID, Name, State, IP, Agent, Region string
				SingBoxOK                  bool
				ConfigVer                  int
				Seen                       int64
			}
			var rows []row
			for _, d := range devs {
				on := "offline"
				if secondary.Online(d, 2*time.Minute) {
					on = "online"
				}
				seen := int64(0)
				if !d.LastSeen.IsZero() {
					seen = d.LastSeen.Unix()
				}
				rows = append(rows, row{d.ID, d.Name, on, d.PublicIP, d.Version, d.Region, d.SingBoxOK, d.ConfigVer, seen})
			}
			out := map[string]any{"secondaries": rows}
			if cv, err := secondary.ConfigVerE(); err == nil {
				out["config_ver"] = cv
			}
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(out)
			return
		}
		if len(devs) == 0 {
			b, err := os.ReadFile(filepath.Join(paths.SecondaryDir(), "bundle.json"))
			if err != nil {
				fmt.Println("no relays registered")
				return
			}
			fmt.Println(string(b))
			return
		}
		for _, d := range devs {
			on := "offline"
			if secondary.Online(d, 2*time.Minute) {
				on = "online"
			}
			seen := int64(0)
			if !d.LastSeen.IsZero() {
				seen = d.LastSeen.Unix()
			}
			fmt.Printf("%s\t%s\t%s\tip=%s\tregion=%s\tsb=%v\tconfig_ver=%d\tagent=%s\tseen=%d\n", d.ID, d.Name, on, d.PublicIP, d.Region, d.SingBoxOK, d.ConfigVer, d.Version, seen)
		}
		configVer, err := secondary.ConfigVerE()
		if err != nil {
			fmt.Fprintln(os.Stderr, "read secondary config version:", err)
			os.Exit(1)
		}
		fmt.Println("config_ver", configVer)
	default:
		fmt.Fprintln(os.Stderr, "unknown secondary subcommand")
		os.Exit(2)
	}
}

// postProvisionSecondary restores operator-facing state after a clean relay reinstall.
// Reality keys are always new on the secondary; everything else is rebuilt on core + remote.
func postProvisionSecondary(host, sni string) {
	fmt.Println("==> post-provision: forget old SSH host key (reinstall changes fingerprint)")
	_ = execLocal("ssh-keygen", "-f", "/root/.ssh/known_hosts", "-R", host)

	fmt.Println("==> post-provision: mTLS already installed in provision SSH session (no primary→secondary SSH)")
	// Optional later refresh uses agent plane: EnqueueCmd(id, "mtls_refresh") after heartbeat.

	fmt.Println("==> post-provision: keep issued agent tokens (do not wipe before heartbeat)")
	// Do not RemoveByPublicIP(host,"") here — that deleted the token IssueToken just wrote.
	if _, err := secondary.PruneStale(24 * time.Hour); err != nil {
		fmt.Println("  warning: prune stale secondary records:", err)
	}
	if list, err := nodes.List(); err == nil {
		for _, n := range list {
			if n.Role != "secondary" {
				continue
			}
			if n.PublicIP == host || n.PublicIP == "" {
				_ = nodes.Delete(n.ID)
				fmt.Println("  nodes: removed", n.ID)
			}
		}
	}

	fmt.Println("==> post-provision: wait for agent heartbeat (pbk/sid)…")
	dev := secondary.WaitOnlinePBK(host, 90*time.Second)
	if dev == nil {
		fmt.Println("  warn: no heartbeat with PBK within 90s — links may lag until agent checks in")
	} else {
		fmt.Printf("  online id=%s sni=%s pbk=%s…\n", dev.ID, dev.SNI, trimPBK(dev.PBK))
		// Agent-plane path (HTTPS mTLS): optional cert re-pull; not required if provision wrote material.
		if err := secondary.EnqueueCmd(dev.ID, "mtls_refresh"); err != nil {
			fmt.Println("  mtls_refresh enqueue:", err)
		} else {
			fmt.Println("  queued mtls_refresh via agent (HTTPS), not SSH")
		}
		// keep only this device for the IP
		if _, err := secondary.RemoveByPublicIP(host, dev.ID); err != nil {
			fmt.Println("  warning: remove duplicate secondary IP records:", err)
		}
		_, _ = nodes.SetDesiredHostname(dev.ID, "nd-secondary")
		_ = secondary.Rename(dev.ID, "nd-secondary")
	}

	fmt.Println("==> post-provision: re-apply core sing-box (uplink / routing)")
	if err := vpn.ApplyConfig(); err != nil {
		fmt.Println("  apply:", err)
	} else {
		fmt.Println("  apply: ok")
		_ = execLocal("systemctl", "try-restart", "sing-box")
	}

	fmt.Println("==> post-provision: refresh all client links (new secondary keys)")
	if n, err := vpn.RefreshLinks(""); err != nil {
		fmt.Println("  refresh-links:", err)
	} else {
		fmt.Println("  refresh-links: refreshed", n)
	}

	fmt.Println("==> post-provision: local backup only (no primary→secondary SSH/scp)")
	// Offsite mirror to secondary is not done over SSH. Model: agent pulls from primary
	// over mTLS HTTPS later (backup_pull cmd) or operator seeds from Mac once.
	// SSH offsite peer disabled — primary keeps local backups only until agent pull exists
	if path, err := install.Backup(); err != nil {
		fmt.Println("  backup now:", err)
	} else {
		fmt.Println("  backup (primary local):", path)
	}

	fmt.Println("==> post-provision: remember SNI", sni)
	_ = vpn.RememberSecondarySNI(sni)
	_ = os.WriteFile(filepath.Join(paths.EtcDir(), "secrets", "last_secondary_host"), []byte(host+"\n"), 0o600)

	// final prune pass
	if _, err := secondary.PruneDuplicates(); err != nil {
		fmt.Println("  warning: final secondary duplicate prune:", err)
	}
	fmt.Println("==> post-provision: done — secondary VPN plane ready (new Reality keys only); run: netductor fleet provision-secondary extras or fleet bootstrap")
}

func trimPBK(s string) string {
	if len(s) <= 12 {
		return s
	}
	return s[:8] + "…"
}

func execLocal(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	return c.Run()
}
