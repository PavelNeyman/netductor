package stack

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/PavelNeyman/netductor/internal/cleanup"
	"github.com/PavelNeyman/netductor/internal/firewall"
	"github.com/PavelNeyman/netductor/internal/install"
	"github.com/PavelNeyman/netductor/internal/integrity"
	"github.com/PavelNeyman/netductor/internal/notify"
	"github.com/PavelNeyman/netductor/internal/secondary"
	ndupdate "github.com/PavelNeyman/netductor/internal/update"
	"github.com/PavelNeyman/netductor/internal/version"
)

// CommitOpts controls install-from-stage (Phase B).
type CommitOpts struct {
	NoBackup        bool
	SkipSecondaries bool // control-only
	SkipReadyCheck  bool // emergency: allow commit without ready.json (still needs staged files)
	SkipPins        bool // skip sing-box pin plane after ND install
}

// CommitFromStage installs control binaries from durable fleet stage, then queues
// upgrade:vX on secondaries (they prefer local stage when present).
func CommitFromStage(tag string, opts CommitOpts) error {
	if ok, why := IsPinned(); ok {
		return fmt.Errorf("stack pinned — unpin first: %s", why)
	}
	tag = NormalizeTag(tag)
	if tag == "" {
		return fmt.Errorf("empty tag")
	}
	if t2, err := ndupdate.ValidReleaseTag(tag); err != nil {
		return err
	} else {
		tag = t2
	}

	if err := RecoverIncompleteApply(); err != nil {
		return err
	}
	if !TryAcquireApplyLock(tag) {
		_, cur, _ := ApplyInProgress()
		return fmt.Errorf("apply already in progress: %s", cur)
	}
	defer ClearApplyLock()
	if _, err := ndupdate.BeginNodeApply(tag, ""); err != nil {
		return fmt.Errorf("update job registry: %w", err)
	}
	applyOK := false
	var applyFail error
	defer func() {
		if applyOK {
			_, _ = ndupdate.FinishNodeApply(true, "")
		} else {
			msg := ""
			if applyFail != nil {
				msg = applyFail.Error()
			}
			_, _ = ndupdate.FinishNodeApply(false, msg)
		}
	}()
	defer func() { _ = notify.FlushAlerts(true) }()

	cur := verNorm(version.Running())
	want := verNorm(tag)
	if cur != "" && want != "" && verLess(want, cur) {
		applyFail = fmt.Errorf("refuse downgrade: running %s > target %s", cur, want)
		return applyFail
	}
	if cur != "" && want != "" && cur == want {
		fmt.Fprintf(os.Stderr, "stack commit: already running %s — refresh metadata + push egress/pin\n", tag)
		ndupdate.WriteVERSION(tag)
		saveCurrent(tag)
		_ = integrity.WriteManifest()
		_ = install.EnsureHostBaseline(firewall.DetectRole())
		var fleetErr error
		if !opts.SkipPins {
			if err := ensureSingBoxPinAfterCommit(); err != nil {
				fmt.Fprintln(os.Stderr, "sing-box pin after commit:", err)
				notify.AlertOnce("stack:pin-sb:"+tag, "⚠️ sing-box pin after commit: "+err.Error())
				fleetErr = fmt.Errorf("sing-box pin: %w", err)
			}
		}
		if !opts.SkipSecondaries {
			queuedAt, ids := queueSecondaryUpgrades(tag)
			if len(ids) == 0 {
				fmt.Fprintln(os.Stderr, "no online secondaries queued for upgrade")
				if fleetErr == nil {
					fleetErr = fmt.Errorf("no online secondaries queued for upgrade")
				}
			} else if err := WaitSecondaryUpgrades(tag, 20*time.Minute, queuedAt, ids); err != nil {
				fmt.Fprintln(os.Stderr, "secondary upgrade wait:", err)
				notify.AlertOnce("stack:commit-ok:"+tag, "✅ Control already <code>"+tag+"</code>; ⚠️ egress: "+err.Error())
				if fleetErr == nil {
					fleetErr = fmt.Errorf("egress upgrade: %w", err)
				}
			}
		}
		if fleetErr != nil {
			// M69: do not mark apply success when egress/pin failed.
			applyFail = fleetErr
			applyOK = false
			return fleetErr
		}
		applyOK = true
		notify.AlertOnce("stack:commit-ok:"+tag, "✅ Stack already at <code>"+tag+"</code> (metadata + egress/pin)")
		return nil
	}

	if !opts.SkipReadyCheck && !ReadyFresh(tag, readyTTLDefault) {
		applyFail = fmt.Errorf("local stage not ready for %s — run: netductor stack prepare %s", tag, tag)
		return applyFail
	}
	nodeStage := filepath.Join(StageDir(tag), "netductor")
	tgStage := filepath.Join(StageDir(tag), "netductor-tg")
	for _, p := range []string{nodeStage, tgStage} {
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() || st.Size() < 1024 {
			applyFail = fmt.Errorf("missing staged binary %s — run prepare first", p)
			return applyFail
		}
	}

	if !opts.SkipSecondaries {
		devs := secondary.List()
		offline := []string{}
		for _, d := range devs {
			if !secondary.Online(d, 2*time.Minute) {
				offline = append(offline, d.ID)
			}
		}
		if len(offline) > 0 {
			applyFail = fmt.Errorf("strict commit: offline secondaries: %s", strings.Join(offline, ","))
			return applyFail
		}
	}

	if err := cleanupTerminalAttempt(attemptDir()); err != nil {
		applyFail = fmt.Errorf("clean previous apply evidence: %w", err)
		return applyFail
	}
	if !opts.NoBackup {
		fmt.Fprintln(os.Stderr, "stack commit: pre-backup")
		path, err := install.Backup()
		if err != nil {
			applyFail = fmt.Errorf("pre-backup required: %w", err)
			notify.AlertOnce("stack:commit-fail:"+tag, "🔴 Stack commit failed (backup): "+err.Error())
			return applyFail
		}
		fmt.Fprintln(os.Stderr, "backup:", path)
		_, _ = install.WaitForBackupPull(12*time.Second, time.Now().UTC().Add(-2*time.Second), "", nil)
	}

	fmt.Fprintln(os.Stderr, "stack commit from stage:", tag)
	notify.AlertOnce("stack:commit:"+tag, "⬆️ Stack commit <code>"+tag+"</code> from stage")

	// Copy stage into transient apply stage dir expected by install helpers (or install directly).
	if err := installStagedPair(nodeStage, tgStage); err != nil {
		applyFail = rollbackApplyFailure(attemptDir(), fmt.Errorf("install staged pair: %w", err))
		notify.AlertOnce("stack:commit-fail:"+tag, "🔴 Stack commit failed (install): "+applyFail.Error())
		return applyFail
	}
	if err := exec.Command("systemctl", "daemon-reload").Run(); err != nil {
		applyFail = rollbackApplyFailure(attemptDir(), fmt.Errorf("systemctl daemon-reload: %w", err))
		return applyFail
	}
	_ = exec.Command("systemctl", "reset-failed", "netductor-api", "netductor-telegram-bot").Run()
	if err := exec.Command("systemctl", "restart", "netductor-api").Run(); err != nil {
		applyFail = rollbackApplyFailure(attemptDir(), fmt.Errorf("restart api: %w", err))
		return applyFail
	}
	fmt.Fprintln(os.Stderr, "stack commit: waiting for API health")
	if !waitAPIHealthy(30 * time.Second) {
		applyFail = rollbackApplyFailure(attemptDir(), fmt.Errorf("API health did not complete"))
		return applyFail
	}
	if err := exec.Command("systemctl", "restart", "netductor-telegram-bot").Run(); err != nil {
		applyFail = rollbackApplyFailure(attemptDir(), fmt.Errorf("restart tg: %w", err))
		return applyFail
	}

	failed := postInstallHealth()
	if len(failed) > 0 {
		applyFail = rollbackApplyFailure(attemptDir(), fmt.Errorf("health failed: %v", failed))
		notify.AlertOnce("stack:health:"+tag, "🔴 Stack commit health: "+strings.Join(failed, ", "))
		return applyFail
	}
	fmt.Fprintln(os.Stderr, "stack commit checks passed", tag)

	if err := ensureHostBaselineAfterInstall(firewall.DetectRole()); err != nil {
		applyFail = rollbackApplyFailure(attemptDir(), fmt.Errorf("host baseline: %w", err))
		return applyFail
	}
	if err := preparePrevSnapshot(tag); err != nil {
		applyFail = rollbackApplyFailure(attemptDir(), fmt.Errorf("prepare last-good: %w", err))
		return applyFail
	}
	if err := commitInstalledPair(attemptDir()); err != nil {
		applyFail = rollbackApplyFailure(attemptDir(), fmt.Errorf("commit pair: %w", err))
		return applyFail
	}
	applyOK = true
	ndupdate.WriteVERSION(tag)
	saveCurrent(tag)
	if err := promotePrevSnapshot(); err != nil {
		applyFail = fmt.Errorf("promote last-good: %w", err)
		return applyFail
	}
	if err := integrity.WriteManifest(); err != nil {
		fmt.Fprintln(os.Stderr, "warn: write integrity manifest:", err)
	}

	var fleetErr error
	if !opts.SkipPins {
		if err := ensureSingBoxPinAfterCommit(); err != nil {
			fmt.Fprintln(os.Stderr, "sing-box pin after commit:", err)
			notify.AlertOnce("stack:pin-sb:"+tag, "⚠️ sing-box pin after commit: "+err.Error())
			fleetErr = fmt.Errorf("sing-box pin: %w", err)
		}
	}

	if !opts.SkipSecondaries {
		queuedAt, ids := queueSecondaryUpgrades(tag)
		if len(ids) == 0 {
			fmt.Fprintln(os.Stderr, "no online secondaries queued for upgrade")
			notify.AlertOnce("stack:commit-ok:"+tag, "✅ Control <code>"+tag+"</code> committed; ⚠️ no online egress queued")
			if fleetErr == nil {
				fleetErr = fmt.Errorf("no online secondaries queued for upgrade")
			}
		} else {
			fmt.Fprintln(os.Stderr, "stack commit: waiting secondary upgrades…")
			if err := WaitSecondaryUpgrades(tag, 20*time.Minute, queuedAt, ids); err != nil {
				fmt.Fprintln(os.Stderr, "secondary upgrade wait:", err)
				notify.AlertOnce("stack:commit-ok:"+tag, "✅ Control <code>"+tag+"</code> committed; ⚠️ egress: "+err.Error())
				if fleetErr == nil {
					fleetErr = fmt.Errorf("egress upgrade: %w", err)
				}
			} else if fleetErr == nil {
				notify.AlertOnce("stack:commit-ok:"+tag, "✅ Fleet commit <code>"+tag+"</code> (control + egress)")
			}
		}
	} else if fleetErr == nil {
		notify.AlertOnce("stack:commit-ok:"+tag, "✅ Stack commit <code>"+tag+"</code> (control-only)")
		printSecondaryUpgradeHint(tag)
	}

	if !opts.NoBackup {
		fmt.Fprintln(os.Stderr, "stack commit: post-apply backup_pull")
		if _, _, _, err := install.RetryBackupOffsite(); err != nil {
			fmt.Fprintln(os.Stderr, "backup post-apply:", err)
		}
	}
	_ = notify.FlushAlerts(true)
	_ = cleanupTerminalAttempt(attemptDir())
	if rep := cleanup.Run(true); len(rep.Items) > 0 {
		fmt.Fprintln(os.Stderr, "stack cleanup:", rep.FreedHuman, len(rep.Items), "item(s)")
	}
	// Drop durable fleet stage for this tag after successful control commit (egress has own stage).
	_ = os.RemoveAll(StageDir(tag))
	_ = PruneStages("", 48*time.Hour)
	// ND pair is live; still surface pin/S failure to caller (CLI non-zero).
	if fleetErr != nil {
		applyFail = fleetErr
		applyOK = true
		return fleetErr
	}
	applyOK = true
	return nil
}

// queueSecondaryUpgrades enqueues upgrade:vX on online secondaries.
// Returns after (LastCmdAt filter) and IDs successfully queued (wait only these).
func queueSecondaryUpgrades(tag string) (after time.Time, queuedIDs []string) {
	tag = NormalizeTag(tag)
	ver := strings.TrimPrefix(tag, "v")
	cmd := "upgrade:" + ver
	after = time.Now().UTC().Add(-2 * time.Second)
	for _, d := range secondary.List() {
		if !secondary.Online(d, 2*time.Minute) {
			fmt.Fprintln(os.Stderr, "skip offline secondary", d.ID)
			continue
		}
		if err := secondary.EnqueueCmd(d.ID, cmd); err != nil {
			fmt.Fprintln(os.Stderr, "enqueue", d.ID, err)
			notify.AlertOnce("stack:secondary-queue:"+d.ID, "⚠️ queue "+cmd+" on "+d.ID+": "+err.Error())
			continue
		}
		queuedIDs = append(queuedIDs, d.ID)
		fmt.Fprintln(os.Stderr, "queued", cmd, "for", d.ID)
	}
	return after, queuedIDs
}

// postInstallHealth mirrors apply health subset used after pair install.
func postInstallHealth() []string {
	var failed []string
	for _, u := range []string{"netductor-api", "netductor-telegram-bot"} {
		out, err := exec.Command("systemctl", "is-active", u).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != "active" {
			failed = append(failed, u+"="+strings.TrimSpace(string(out)))
		}
	}
	return failed
}

// ApplyFleet is prepare (strict) + wait + commit. One-shot happy path.
func ApplyFleet(tag string, noBackup bool, skipPins bool) error {
	tag = NormalizeTag(tag)
	rep, err := PrepareFleetStrict(tag)
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	fmt.Fprintf(os.Stderr, "prepare: %s\n", rep.Detail)
	if len(rep.Targets) > 0 {
		wrep, werr := WaitPrepareEgress(tag, 15*time.Minute, rep.QueuedAt, rep.QueuedIDs)
		if werr != nil {
			return fmt.Errorf("prepare wait: %w (%s)", werr, wrep.Detail)
		}
		fmt.Fprintln(os.Stderr, "prepare wait:", wrep.Detail)
	}
	return CommitFromStage(tag, CommitOpts{NoBackup: noBackup, SkipPins: skipPins})
}

// ApplyDefault: fleet when secondaries exist, else primary-only ApplyOpts.
func ApplyDefault(tag string, noBackup bool, skipPins bool) error {
	if len(secondary.List()) == 0 {
		fmt.Fprintln(os.Stderr, "stack apply: no secondaries in registry — control-only train (no egress prepare/upgrade)")
		err := ApplyOpts(tag, noBackup)
		if err != nil {
			return err
		}
		if !skipPins {
			if perr := ensureSingBoxPinAfterCommit(); perr != nil {
				fmt.Fprintln(os.Stderr, "warn: sing-box pin after apply:", perr)
			}
		}
		return nil
	}
	return ApplyFleet(tag, noBackup, skipPins)
}

func ensureSingBoxPinAfterCommit() error {
	fmt.Fprintln(os.Stderr, "stack commit: sing-box pin plane")
	before := singBoxVersionLine()
	// Prefer on-disk netductor so pin constants match the committed release, not the
	// pre-upgrade process image that is still running stack apply/commit.
	nd := "/usr/local/bin/netductor"
	if st, err := os.Stat(nd); err == nil && st.Mode().IsRegular() {
		cmd := exec.Command(nd, "install", "singbox-bin")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("install singbox-bin (on-disk netductor): %w", err)
		}
	} else if err := install.InstallSingBoxBinaryOnly(); err != nil {
		return err
	}
	after := singBoxVersionLine()
	cfg := "/usr/local/etc/sing-box/config.json"
	if st, err := os.Stat(cfg); err == nil && st.Mode().IsRegular() {
		if out, err := exec.Command("/usr/local/bin/sing-box", "check", "-c", cfg).CombinedOutput(); err != nil {
			return fmt.Errorf("sing-box check: %v %s", err, strings.TrimSpace(string(out)))
		}
	}
	activeOut, _ := exec.Command("systemctl", "is-active", "sing-box").CombinedOutput()
	active := strings.TrimSpace(string(activeOut)) == "active"
	if before != after || !active {
		_ = exec.Command("systemctl", "restart", "sing-box").Run()
		if out, err := exec.Command("systemctl", "is-active", "sing-box").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "active" {
			return fmt.Errorf("sing-box not active after pin: %s", strings.TrimSpace(string(out)))
		}
	} else {
		fmt.Fprintln(os.Stderr, "stack commit: sing-box pin unchanged, skip restart")
	}
	// Refresh integrity when binary may have changed; skip no-op pin to avoid churn.
	if before != after {
		if err := integrity.UpdateFileHashes([]string{"/usr/local/bin/sing-box"}); err != nil {
			return fmt.Errorf("integrity sing-box: %w", err)
		}
		fmt.Fprintln(os.Stderr, "stack commit: sing-box at pin, integrity updated")
	}
	return nil
}

func singBoxVersionLine() string {
	out, err := exec.Command("/usr/local/bin/sing-box", "version").CombinedOutput()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}


// WaitSecondaryUpgrades polls until every ID in expectIDs reports LastCmd upgrade:vX ok or timeout.
// expectIDs = queueSecondaryUpgrades result (not the full registry). Stale LastCmdAt ignored.
func WaitSecondaryUpgrades(tag string, timeout time.Duration, after time.Time, expectIDs []string) error {
	tag = NormalizeTag(tag)
	ver := strings.TrimPrefix(tag, "v")
	prefix := "upgrade:" + ver
	if timeout <= 0 {
		timeout = 20 * time.Minute
	}
	if len(expectIDs) == 0 {
		return fmt.Errorf("no secondaries expected for upgrade wait")
	}
	want := map[string]struct{}{}
	for _, id := range expectIDs {
		want[id] = struct{}{}
	}
	deadline := time.Now().Add(timeout)
	for {
		devs := secondary.List()
		byID := map[string]secondary.Device{}
		for _, d := range devs {
			byID[d.ID] = d
		}
		pending, failed, done := 0, 0, 0
		for id := range want {
			d, ok := byID[id]
			if !ok {
				pending++
				continue
			}
			lc := strings.TrimSpace(d.LastCmd)
			log := d.LastCmdLog
			fresh := after.IsZero() || !d.LastCmdAt.Before(after)
			if !fresh {
				pending++
				continue
			}
			okDone := (lc == prefix || strings.HasPrefix(lc, prefix)) && d.LastCmdOK &&
				strings.Contains(log, "DONE v"+ver)
			if okDone {
				done++
				continue
			}
			if (lc == prefix || strings.HasPrefix(lc, prefix)) && !d.LastCmdOK && d.LastCmd != "" {
				failed++
				continue
			}
			pending++
		}
		if failed > 0 {
			return fmt.Errorf("secondary upgrade failed on %d node(s)", failed)
		}
		if pending == 0 && done == len(want) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timeout waiting secondary upgrade (done=%d pending=%d expected=%d)", done, pending, len(want))
		}
		time.Sleep(5 * time.Second)
	}
}
