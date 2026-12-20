package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/PavelNeyman/netductor/internal/guest"
)

// guestUCILive reports whether OpenWrt has network.guest interface section.
func guestUCILive() bool {
	out, err := exec.Command("uci", "-q", "get", "network.guest").CombinedOutput()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) != ""
}

const guestReconcileFailTTL = 6 * time.Hour

// reconcileGuestOnBoot: if guest.json says enabled but UCI is missing (post-reboot
// / partial deploy), try one re-apply. Soft PARTIAL path (M24).
// Fail marker expires after guestReconcileFailTTL so a later boot can retry;
// permanent success marker (live/ok) still skips.
func reconcileGuestOnBoot() {
	marker := filepath.Join(agentDir(), "guest_reconcile_done")
	if st, err := os.Stat(marker); err == nil {
		b, _ := os.ReadFile(marker)
		body := string(b)
		if strings.HasPrefix(body, "fail:") {
			if time.Since(st.ModTime()) < guestReconcileFailTTL {
				return
			}
			_ = os.Remove(marker) // allow retry after TTL
		} else {
			// live / ok — do not loop
			return
		}
	}
	gc, err := guest.LoadConfig(guestConfigPath())
	if err != nil || !gc.Enabled {
		return
	}
	if guestUCILive() {
		_ = os.WriteFile(marker, []byte("live\n"), 0o600)
		return
	}
	fmt.Fprintln(os.Stderr, "guest: enabled in config but UCI missing — reconciling once")
	note := applyGuestNetwork(gc, false)
	if strings.HasPrefix(note, "guest:") || uciBatchFailed(note) {
		fmt.Fprintln(os.Stderr, "guest reconcile failed:", note)
		// Align intent with reality (same as guest enable CLI on UCI fail).
		gc.Enabled = false
		if err := guest.SaveConfig(guestConfigPath(), gc); err != nil {
			fmt.Fprintln(os.Stderr, "guest reconcile: save enabled=false:", err)
		}
		_ = os.WriteFile(marker, []byte("fail:"+note+"\n"), 0o600)
		return
	}
	fmt.Fprintln(os.Stderr, "guest reconcile ok")
	_ = os.WriteFile(marker, []byte("ok\n"), 0o600)
}
