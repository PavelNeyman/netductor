package install

import (
	"fmt"
	"os"
)

// InstallClientAdsTimer refreshes client remote ads rule-set artifacts every 24h (primary).
func InstallClientAdsTimer() error {
	bin := "/usr/local/bin/netductor"
	unit := fmt.Sprintf(`[Unit]
Description=Netductor client ads rule-set update
After=network-online.target

[Service]
Type=oneshot
ExecStart=%s vpn client-ads update
`, bin)
	timer := `[Unit]
Description=Netductor client ads every 24 hours

[Timer]
OnBootSec=15min
OnUnitActiveSec=24h
AccuracySec=15min
Persistent=true

[Install]
WantedBy=timers.target
`
	if err := writeUnit("netductor-client-ads.service", unit); err != nil {
		return err
	}
	if err := writeUnit("netductor-client-ads.timer", timer); err != nil {
		return err
	}
	if err := run("systemctl", "enable", "netductor-client-ads.timer"); err != nil {
		return fmt.Errorf("enable client-ads timer: %w", err)
	}
	if err := run("systemctl", "start", "netductor-client-ads.timer"); err != nil {
		return fmt.Errorf("start client-ads timer: %w", err)
	}
	fmt.Fprintln(os.Stderr, "client-ads timer enabled (24h)")
	return nil
}
