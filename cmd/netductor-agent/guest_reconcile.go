package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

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

// reconcileGuestOnBoot: if guest.json says enabled but UCI is missing (post-reboot
// / partial deploy), try one re-apply. Soft PARTIAL path (M24).
func reconcileGuestOnBoot() {
	marker := filepath.Join(agentDir(), "guest_reconcile_done")
	if _, err := os.Stat(marker); err == nil {
		return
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
		// Leave enabled=true so a later template/cmd can retry; marker avoids loop storm
		_ = os.WriteFile(marker, []byte("fail:"+note+"\n"), 0o600)
		return
	}
	fmt.Fprintln(os.Stderr, "guest reconcile ok")
	_ = os.WriteFile(marker, []byte("ok\n"), 0o600)
}
