package main

import (
	"fmt"
	ndver "github.com/PavelNeyman/netductor/internal/version"

	"github.com/PavelNeyman/netductor/internal/opcatalog"
	"os"
	"strings"

	"github.com/PavelNeyman/netductor/internal/audit"
	"github.com/PavelNeyman/netductor/internal/firewall"
	"github.com/PavelNeyman/netductor/internal/install"
	"github.com/PavelNeyman/netductor/internal/ndconfig"
	"github.com/PavelNeyman/netductor/internal/notify"
)

// Node control-plane binary (VPS). No deploy/TUI/operator serve.

func main() {
	// version/help before config load (fast path for version.Running probes)
	if len(os.Args) >= 2 {
		switch os.Args[1] {
		case "version", "-v", "--version":
			fmt.Printf("netductor %s (node)\n", ndver.Release)
			return
		case "help", "-h", "--help":
			printHelp()
			return
		}
	}
	ndconfig.Load()
	initPolicyHook()
	firewall.AlertFunc = func(key, msg string) { notify.AlertOnce(key, msg) }

	if len(os.Args) < 2 {
		printHelp()
		os.Exit(0)
	}
	switch os.Args[1] {
	case "version", "-v", "--version":
		fmt.Printf("netductor %s (node)\n", ndver.Release)
	case "help", "-h", "--help":
		printHelp()
	case "host-audit", "hoster-audit":
		runHostAudit(os.Args[2:])
	case "vps-check", "vpscheck":
		runVPSCheck(os.Args[2:])
	case "integrity":
		runIntegrity(os.Args[2:])
	case "host-baseline":
		runHostBaseline(os.Args[2:])
	case "servicenet", "service-net":
		runServiceNet(os.Args[2:])
	case "firewall":
		runFirewall(os.Args[2:])
	case "smoke":
		os.Exit(runSmoke(os.Args[2:]))
	case "job", "jobs":
		runJobsCLI(os.Args[2:])
	case "aptguard", "apt-guard":
		runAptGuard(os.Args[2:])
	case "migrate":
		runMigrate(os.Args[2:])
	case "doctor":
		if len(os.Args) > 2 && os.Args[2] == "--legacy" {
			fmt.Fprintln(os.Stderr, "legacy doctor removed")
			os.Exit(2)
		}
		os.Exit(runDoctorNative())
	case "vpn":
		runVPN(os.Args[2:])
	case "services":
		runServices(os.Args[2:])
	case "policy":
		runPolicyCLI(os.Args[2:])
	case "ssh-hosts", "known-hosts":
		runSSHHosts(os.Args[2:])
	case "sites":
		runSites(os.Args[2:])
	case "nodes":
		runNodes(os.Args[2:])
	case "control":
		runControl(os.Args[2:])
	case "node-status":
		runNodeStatus(os.Args[2:])
	case "cluster":
		runCluster(os.Args[2:])
	case "mtls":
		runMTLS(os.Args[2:])
	case "tg-alerts":
		runTGAlerts(os.Args[2:])
	case "cleanup", "cleanup-legacy":
		runCleanupLegacy(os.Args[2:])
	case "api-public":
		runAPIPublic(os.Args[2:])
	case "inventory":
		runInventory(os.Args[2:])
	case "svc-paths":
		runSvcPaths(os.Args[2:])
	case "uplink-mux":
		runUplinkMux(os.Args[2:])
	case "tls":
		runTLS(os.Args[2:])
	case "redirect-serve", "import-redirect":
		runRedirectServe(os.Args[2:])
	case "logs":
		runLogs(os.Args[2:])
	case "channel", "channels":
		runChannel(os.Args[2:])
	case "secondary":
		runSecondary(os.Args[2:])
	case "addons", "addon":
		runAddons(os.Args[2:])
	case "git":
		os.Exit(runGit(os.Args[2:]))
	case "registry":
		os.Exit(runRegistry(os.Args[2:]))
	case "ci":
		os.Exit(runCI(os.Args[2:]))
	case "edge":
		runEdgeCLI(os.Args[2:])
	case "nvr":
		runNVR(os.Args[2:])
	case "opcatalog", "catalog-matrix":
		fmt.Print(opcatalog.MatrixMarkdown())
		return
	case "status":
		runStatus(os.Args[2:])
	case "install":
		runInstall(os.Args[2:])
	case "probe":
		runProbe(os.Args[2:])
	case "collect":
		os.Exit(runCollect())
	case "audit":
		n := 50
		if len(os.Args) > 2 && os.Args[2] == "tail" && len(os.Args) > 3 {
			fmt.Sscanf(os.Args[3], "%d", &n)
		}
		for _, e := range audit.Tail(n) {
			fmt.Println(e)
		}
	case "dns":
		runDNS(os.Args[2:])
	case "domain":
		runDomain(os.Args[2:])
	case "recovery":
		runRecovery(os.Args[2:])
	case "backup":
		runBackupCmd(os.Args[2:])
	case "fleet":
		runFleet(os.Args[2:])
	case "restore":
		key, arch := "", ""
		for i := 2; i < len(os.Args); i++ {
			a := os.Args[i]
			if a == "--key" && i+1 < len(os.Args) {
				i++
				key = os.Args[i]
				continue
			}
			if !strings.HasPrefix(a, "-") && arch == "" {
				arch = a
			}
		}
		if arch == "" {
			fmt.Fprintln(os.Stderr, "usage: netductor restore --key KEY (required; offline) <archive.ndenc|tar.gz>")
			os.Exit(2)
		}
		if err := install.Restore(arch, key); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("restored")
	case "recover":
		key, arch, fromSec, fromBuild, recTok := "", "", "", "", ""
		for i := 2; i < len(os.Args); i++ {
			a := os.Args[i]
			if a == "--key" && i+1 < len(os.Args) {
				i++
				key = os.Args[i]
				continue
			}
			if a == "--from-secondary" && i+1 < len(os.Args) {
				i++
				fromSec = os.Args[i]
				continue
			}
			if a == "--from-build-host" && i+1 < len(os.Args) {
				i++
				fromBuild = os.Args[i]
				continue
			}
			if a == "--recovery-token" && i+1 < len(os.Args) {
				i++
				recTok = os.Args[i]
				continue
			}
			if !strings.HasPrefix(a, "-") && arch == "" {
				arch = a
			}
		}
		if fromBuild != "" {
			if err := install.RecoverFromBuildHost(fromBuild, recTok, key); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println("recovered from build-host")
			return
		}
		if fromSec != "" {
			if err := install.RecoverFromSecondary(fromSec, recTok, key); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println("recovered from secondary")
			return
		}
		if arch == "" {
			fmt.Fprintln(os.Stderr, "usage: netductor recover --key KEY (required; offline) <archive.ndenc>")
			fmt.Fprintln(os.Stderr, "   or: netductor recover --from-secondary URL --recovery-token TOKEN --key KEY")
			fmt.Fprintln(os.Stderr, "   or: netductor recover --from-build-host URL --recovery-token TOKEN --key KEY")
			os.Exit(2)
		}
		if err := install.Recover(arch, key); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("recovered")
	case "self-install":
		runSelfInstall()
	case "stack":
		runStack(os.Args[2:])
	case "project", "projects":
		os.Exit(runProject(os.Args[2:]))
	case "build-host", "buildhost":
		os.Exit(runBuildHost(os.Args[2:]))
	case "release":
		os.Exit(runRelease(os.Args[2:]))
	case "update":
		runUpdate(true)
	case "serve":
		runServe(os.Args[2:])
	case "completion":
		runCompletion(os.Args[2:])
	case "deploy", "operator", "credentials", "tui", "menu":
		fmt.Fprintf(os.Stderr, "%s: not available on the node binary — use netductor-op on the workstation\n", os.Args[1])
		os.Exit(2)
	default:
		fmt.Fprintf(os.Stderr, "unknown: %s\n", os.Args[1])
		os.Exit(1)
	}
}

func printHelp() {
	fmt.Print(`netductor — node control plane (VPS / primary / secondary)

Global:  -h/--help · -v/--version · completion bash|zsh
Common:  --json · --dry-run (where mutations are reversible)

Host / baseline
  install · serve · host-baseline · host-audit · vps-check · doctor · cleanup
  firewall · servicenet · aptguard · migrate · stack · status · logs

Fleet / channel
  secondary · svc-paths · channel · fleet · inventory · nodes · sites
  mtls · api-public · uplink-mux

VPN / edge
  vpn · policy · services · edge · nvr · dns · domain

Operator / release (node-side)
  update · release · build-host · project · git · registry · ci · backup · restore
  tg-alerts · completion

Workstation deploy / TUI: use netductor-op (not this binary).
Flags: prefer "noun verb --flags" (CF-18.3); legacy order kept where already used.
`)
}
