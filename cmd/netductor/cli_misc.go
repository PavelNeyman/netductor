package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/PavelNeyman/netductor/internal/paths"

	gitstore "github.com/PavelNeyman/netductor/internal/git"
	"github.com/PavelNeyman/netductor/internal/install"
	"github.com/PavelNeyman/netductor/internal/probes"
	"github.com/PavelNeyman/netductor/internal/stack"
	ndupdate "github.com/PavelNeyman/netductor/internal/update"
	ndver "github.com/PavelNeyman/netductor/internal/version"
)

func lookPath(names ...string) string {
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
		for _, d := range []string{"/usr/local/bin", "/opt/netductor/bin"} {
			c := filepath.Join(d, n)
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return c
			}
		}
	}
	return ""
}

func runStatus(args []string) {
	o := parseCLIOpts(args)
	units := []string{"sing-box", "blocky", "netductor-api", "netductor-telegram-bot"}
	stMap := map[string]string{}
	for _, u := range units {
		out, _ := exec.Command("systemctl", "is-active", u).Output()
		st := strings.TrimSpace(string(out))
		if st == "" {
			st = "inactive"
		}
		stMap[u] = st
	}
	if o.JSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"units": stMap, "release": ndver.Release})
		return
	}
	for _, u := range units {
		fmt.Printf("  %s: %s\n", u, stMap[u])
	}
}

func runBackupCmd(args []string) {
	if len(args) > 0 {
		switch args[0] {
		case "peer-set":
			if len(args) < 2 {
				fmt.Fprintln(os.Stderr, "usage: netductor backup peer-set root@host:/var/lib/netductor/backups/peers/core/")
				os.Exit(2)
			}
			opts := ""
			if len(args) > 2 {
				opts = strings.Join(args[2:], " ")
			}
			if err := install.SetBackupPeer(args[1], opts); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println(install.BackupPeerStatus())
			return
		case "peer-status", "status":
			fmt.Println(install.BackupPeerStatus())
			return
		case "schedule":
			s := install.LoadBackupSchedule()
			fmt.Println(install.FormatBackupSchedule(s))
			if len(args) >= 4 && (args[1] == "set" || args[1] == "--set") {
				// netductor backup schedule set <hour> <minute> [utc|local]
				h, err1 := strconv.Atoi(args[2])
				m, err2 := strconv.Atoi(args[3])
				if err1 != nil || err2 != nil {
					fmt.Fprintln(os.Stderr, "usage: netductor backup schedule set <hour> <minute> [utc|local]")
					os.Exit(2)
				}
				s.Hour, s.Minute = h, m
				s.UTC = true
				if len(args) >= 5 && (args[4] == "local" || args[4] == "0") {
					s.UTC = false
				}
				if err := install.SaveBackupSchedule(s); err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(1)
				}
				fmt.Println("ok", install.FormatBackupSchedule(s))
			}
			return
		case "secondary-local-timer":
			if err := install.InstallSecondaryLocalBackupTimer(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println("secondary local backup timer enabled")
			return
		case "drill-mark":
			if err := install.MarkRecoverDrill(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println("ok recover-drill marked")
			return
		case "secondary-local", "local-secondary":
			path, err := install.BackupSecondaryLocal()
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println(path)
			return
		case "push-recovery":
			url, tok, file := "", "", ""
			for i := 1; i < len(args); i++ {
				switch args[i] {
				case "--url", "-u":
					if i+1 < len(args) {
						i++
						url = args[i]
					}
				case "--token", "-t":
					if i+1 < len(args) {
						i++
						tok = args[i]
					}
				case "--file", "-f":
					if i+1 < len(args) {
						i++
						file = args[i]
					}
				}
			}
			if err := install.PushBackupRecovery(url, tok, file); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "push-ssh":
			host, port, key, file := "", "52222", "", ""
			for i := 1; i < len(args); i++ {
				switch args[i] {
				case "--host", "-h":
					if i+1 < len(args) {
						i++
						host = args[i]
					}
				case "--port", "-p":
					if i+1 < len(args) {
						i++
						port = args[i]
					}
				case "--key", "-i":
					if i+1 < len(args) {
						i++
						key = args[i]
					}
				case "--file", "-f":
					if i+1 < len(args) {
						i++
						file = args[i]
					}
				}
			}
			if file == "" {
				// latest local
				dir := filepath.Join(paths.StateDir(), "backups")
				ents, _ := os.ReadDir(dir)
				for _, e := range ents {
					n := e.Name()
					if strings.HasSuffix(n, ".ndenc") {
						file = filepath.Join(dir, n)
					}
				}
			}
			if err := install.PushBackupSSH(host, port, key, file); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "now", "run":
			// fallthrough
		case "verify", "list":
			// smoke: latest local archive exists and is non-empty
			dir := filepath.Join(paths.StateDir(), "backups")
			ents, err := os.ReadDir(dir)
			if err != nil {
				fmt.Fprintln(os.Stderr, "no backups dir:", err)
				os.Exit(1)
			}
			var latest string
			var latestSize int64
			for _, e := range ents {
				name := e.Name()
				if !strings.HasSuffix(name, ".ndenc") && !strings.HasSuffix(name, ".tar.gz") {
					continue
				}
				info, err := e.Info()
				if err != nil {
					continue
				}
				if latest == "" || info.ModTime().After(mustStatMod(dir, latest)) {
					latest = name
					latestSize = info.Size()
				}
			}
			if latest == "" || latestSize < 32 {
				fmt.Fprintln(os.Stderr, "FAIL no usable backup archive in", dir)
				os.Exit(1)
			}
			fmt.Printf("OK latest backup %s (%d bytes)\n", filepath.Join(dir, latest), latestSize)
			if args[0] == "list" {
				for _, e := range ents {
					name := e.Name()
					if strings.HasSuffix(name, ".ndenc") || strings.HasSuffix(name, ".tar.gz") {
						info, _ := e.Info()
						if info != nil {
							fmt.Printf("%s\t%d\t%s\n", name, info.Size(), info.ModTime().Format(time.RFC3339))
						}
					}
				}
			}
			return
		}
	}
	path, err := install.Backup()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if n, e := gitstore.EnqueueBackupPullAllBuildHosts(); e == nil {
		fmt.Fprintf(os.Stderr, "backup: queued backup_pull on %d build-host(s)\n", n)
	}
	fmt.Println(path)
}

func runSelfInstall() {
	runUpdate(false)
}

// runUpdate installs from GitHub Releases into /usr/local/bin (FHS).
// usage:
//
//	netductor update check
//	netductor update list [--limit N]
//	netductor update [apply] [version] [--component node|tg|agent] [--no-restart] [--skip-verify] [--no-backup]
func runUpdate(restart bool) {
	args := os.Args[2:]
	if len(args) > 0 {
		switch args[0] {
		case "check", "status":
			force := false
			for _, a := range args[1:] {
				if a == "--refresh" || a == "--force" || a == "-f" {
					force = true
				}
			}
			var st ndupdate.Status
			if force {
				st = ndupdate.CheckStatusForce(ndver.Release)
			} else {
				st = ndupdate.CheckStatus(ndver.Release)
			}
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(st)
			if st.Update {
				os.Exit(0)
			}
			return
		case "jobs", "job":
			snaps := ndupdate.HostJobsSnapshot()
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(map[string]any{"jobs": snaps, "local_version": ndver.Release})
			return
		case "rollback":
			comp := "tg"
			for i := 1; i < len(args); i++ {
				if args[i] == "--component" && i+1 < len(args) {
					i++
					comp = args[i]
				}
			}
			dest, unit := "/usr/local/bin/netductor-tg", "netductor-telegram-bot"
			cid := ndupdate.ComponentTG
			switch comp {
			case "tg", "telegram":
			case "agent", "secondary-agent":
				comp = "agent"
				dest = "/usr/local/bin/netductor-agent"
				unit = "netductor-secondary-agent"
				cid = ndupdate.ComponentAgent
			case "node":
				fmt.Fprintln(os.Stderr, "use: netductor stack rollback")
				os.Exit(2)
			default:
				fmt.Fprintln(os.Stderr, "rollback --component tg|agent")
				os.Exit(2)
			}
			job, err := ndupdate.RollbackHostComponent(ndupdate.HostApplyOpts{
				Component: cid, InstanceID: "local", DestPath: dest, Unit: unit, Restart: true,
			})
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				if job != nil {
					fmt.Fprintln(os.Stderr, "job", job.JobID, job.State)
				}
				os.Exit(1)
			}
			fmt.Println("rolled back", dest, "job", job.JobID, "state", job.State)
			return
		case "list", "releases":
			limit := 15
			force := false
			for i := 1; i < len(args); i++ {
				if (args[i] == "--limit" || args[i] == "-n") && i+1 < len(args) {
					i++
					fmt.Sscanf(args[i], "%d", &limit)
					continue
				}
				if args[i] == "--refresh" || args[i] == "--force" || args[i] == "-f" {
					force = true
				}
			}
			var list []ndupdate.ReleaseInfo
			var err error
			if force {
				list, err = ndupdate.ListReleasesForce(limit)
			} else {
				list, err = ndupdate.ListReleases(limit)
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(map[string]any{"local": ndver.Release, "releases": list, "forced": force})
			return
		case "apply":
			args = args[1:]
		case "github-token", "gh-token", "token":
			runUpdateGitHubToken(args[1:])
			return
		case "--help", "-h", "help":
			fmt.Println("netductor update check|status|list|jobs|rollback [--component tg|agent] [--limit N] [--refresh|--force]")
			fmt.Println("netductor update [apply] [version] [--component node|tg|agent] [--no-restart] [--skip-verify] [--no-backup]")
			fmt.Println("netductor update github-token status|set <token>|clear")
			fmt.Println("  components: node (VPS primary binary), tg (telegram bot), agent (secondary-agent unit on this host)")
			fmt.Println("  edge OpenWrt agent: use agent_update / edge path — not --component agent")
			fmt.Println("  version empty → latest release; prefer explicit tag if latest is broken")
			return
		}
	}
	comp := "node"
	tag := ""
	doRestart := restart
	noBackup := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--component" && i+1 < len(args):
			i++
			comp = args[i]
		case a == "--no-restart":
			doRestart = false
		case a == "--skip-verify":
			_ = os.Setenv("NETDUCTOR_UPDATE_SKIP_VERIFY", "1")
			_ = os.Setenv("NETDUCTOR_UPDATE_SKIP_VERIFY_CONFIRM", "yes")
		case a == "--no-backup":
			noBackup = true
		case a == "--help" || a == "-h":
			fmt.Println("netductor update check|status|list|jobs")
			fmt.Println("netductor update [apply] [version] [--component node|tg|agent] …")
			return
		case strings.HasPrefix(a, "-"):
			// skip unknown flags
		default:
			if tag == "" {
				tag = a
			}
		}
	}
	if !noBackup {
		fmt.Fprintln(os.Stderr, "==> pre-upgrade backup")
		if path, err := install.Backup(); err != nil {
			fmt.Fprintln(os.Stderr, "warn backup:", err)
		} else {
			fmt.Fprintln(os.Stderr, "backup:", path)
			fmt.Fprintln(os.Stderr, "==> wait backup_pull on secondary (up to 15s)")
			acked, pend := install.WaitForBackupPull(15*time.Second, time.Now().UTC().Add(-2*time.Second), "", nil)
			fmt.Fprintf(os.Stderr, "backup_pull: acked=%d pending=%d\n", acked, pend)
		}
	}
	if tag == "" {
		var err error
		tag, err = ndupdate.LatestReleaseTag()
		if err != nil {
			fmt.Fprintln(os.Stderr, "latest:", err)
			os.Exit(1)
		}
	}
	if !strings.HasPrefix(tag, "v") {
		tag = "v" + tag
	}
	dest := "/usr/local/bin/netductor"
	unit := "netductor-api"
	switch comp {
	case "tg", "telegram":
		comp = "tg"
		dest = "/usr/local/bin/netductor-tg"
		unit = "netductor-telegram-bot"
	case "agent", "secondary-agent", "secondary_agent":
		// Host secondary-agent binary/unit only — not OpenWrt edge (see agent_update).
		comp = "agent"
		dest = "/usr/local/bin/netductor-agent"
		unit = "netductor-secondary-agent"
	case "node", "netductor", "":
		comp = "node"
	case "op", "operator":
		fmt.Fprintln(os.Stderr, "component op is updated on Mac via netductor-op update / brew — not this node CLI")
		os.Exit(2)
	case "edge":
		fmt.Fprintln(os.Stderr, "edge agent updates use agent_update / edge control plane — not --component agent")
		os.Exit(2)
	default:
		fmt.Fprintln(os.Stderr, "unknown component", comp, "(want: node|tg|agent)")
		os.Exit(2)
	}
	if !ndupdate.ValidComponent(ndupdate.ComponentID(comp)) && comp != "node" {
		fmt.Fprintln(os.Stderr, "invalid component id", comp)
		os.Exit(2)
	}
	// Single path for primary node+tg: stack orchestrator (lock, pin, no dual-writer).
	if comp == "node" {
		fmt.Fprintln(os.Stderr, "==> stack apply", tag, "(unified update path)")
		if err := stack.ApplyOpts(tag, noBackup); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	fmt.Fprintln(os.Stderr, "==> update", comp, tag, "→", dest)
	// tg/agent: Phase 2 host apply (Resolve + job registry + optional health after restart).
	// node uses stack.ApplyOpts above; never restart unrelated edge agents here.
	compID := ndupdate.ComponentID(comp)
	job, err := ndupdate.ApplyHostComponent(ndupdate.HostApplyOpts{
		Component:  compID,
		InstanceID: "local",
		Tag:        tag,
		DestPath:   dest,
		Unit:       unit,
		Restart:    doRestart,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if job != nil {
			fmt.Fprintln(os.Stderr, "job", job.JobID, "state", job.State)
		}
		os.Exit(1)
	}
	fmt.Println("updated", dest, tag, "job", job.JobID, "state", job.State)
	ndupdate.WriteVERSION(tag)
	// Secondary upgrade is operator-driven only (secondary cmd upgrade / upgrade:vX).
}

func runInstall(args []string) {
	comps := []string{}
	for _, a := range args {
		if a == "--help" || a == "-h" {
			fmt.Println("netductor install [--component name ...]   default: core stack")
			fmt.Println("components: dirs hardening singbox singbox-bin blocky vpn-users api metrics telegram backup lampac")
			return
		}
		if a == "--component" || a == "-c" {
			continue
		}
		if strings.HasPrefix(a, "-") {
			continue
		}
		comps = append(comps, a)
	}
	// allow: install singbox blocky
	if err := install.Run(install.Options{Components: comps}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runProbe(args []string) {
	cfg := probes.Load()
	results := probes.Run(cfg)
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(map[string]any{"probes": results})
	fail := 0
	for _, r := range results {
		if ok, _ := r["ok"].(bool); !ok {
			fail++
		}
	}
	if fail > 0 {
		os.Exit(1)
	}
}

func mustStatMod(dir, name string) time.Time {
	fi, err := os.Stat(filepath.Join(dir, name))
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

func runUpdateGitHubToken(args []string) {
	if len(args) == 0 || args[0] == "status" || args[0] == "check" {
		st := ndupdate.GetTokensStatus()
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(st)
		return
	}
	kind := ndupdate.TokenKindReleases
	switch args[0] {
	case "clear", "delete", "rm":
		if len(args) > 1 && (args[1] == "repos" || args[1] == "releases") {
			kind = args[1]
		}
		if err := ndupdate.ClearTokenKind(kind); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("github token cleared kind=", kind)
	case "set-repos":
		kind = ndupdate.TokenKindRepos
		tok := strings.TrimSpace(strings.Join(args[1:], " "))
		if tok == "" {
			fmt.Fprintln(os.Stderr, "usage: netductor update github-token set-repos <token>")
			os.Exit(1)
		}
		if err := ndupdate.SetTokenKind(kind, tok); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		st := ndupdate.GetTokensStatus()
		fmt.Printf("ok repos=%v releases=%v\n", st.Repos.Configured, st.Releases.Configured)
	case "set-releases", "set":
		if args[0] == "set-releases" {
			kind = ndupdate.TokenKindReleases
			args = append([]string{"set"}, args[1:]...)
		}
		rest := args[1:]
		for i := 0; i < len(rest); i++ {
			if rest[i] == "--kind" && i+1 < len(rest) {
				kind = rest[i+1]
				rest = append(rest[:i], rest[i+2:]...)
				break
			}
		}
		tok := strings.TrimSpace(strings.Join(rest, " "))
		if tok == "" {
			fmt.Fprintln(os.Stderr, "usage: netductor update github-token set [--kind releases|repos] <token>")
			os.Exit(1)
		}
		if err := ndupdate.SetTokenKind(kind, tok); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		st := ndupdate.GetTokensStatus()
		fmt.Printf("ok kind=%s releases=%v repos=%v\n", kind, st.Releases.Configured, st.Repos.Configured)
	default:
		fmt.Fprintln(os.Stderr, "usage: netductor update github-token status|set [--kind releases|repos] <token>|set-repos <token>|clear [repos|releases]")
		os.Exit(1)
	}
}
