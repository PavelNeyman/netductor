package install

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/PavelNeyman/netductor/internal/download"
	"github.com/PavelNeyman/netductor/internal/ndconfig"
	"github.com/PavelNeyman/netductor/internal/upstream"
	"github.com/PavelNeyman/netductor/internal/vpn"
)

// resolveSingBoxTag defaults to upstream.SingBoxPinnedVersion.
// Override only with NETDUCTOR_SINGBOX_TAG (addons/singbox.tag is written for status, not read).
func resolveSingBoxTag() string {
	if v := strings.TrimSpace(os.Getenv("NETDUCTOR_SINGBOX_TAG")); v != "" {
		if !strings.HasPrefix(v, "v") && v != "" && v[0] >= '0' && v[0] <= '9' {
			v = "v" + v
		}
		return v
	}
	return "v" + upstream.SingBoxPinnedVersion
}

// installedSingBoxVersion returns the version reported by /usr/local/bin/sing-box (no "v"), or "".
func installedSingBoxVersion() string {
	out, err := exec.Command("/usr/local/bin/sing-box", "version").CombinedOutput()
	if err != nil {
		return ""
	}
	// first line often: "sing-box version 1.14.9"
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		low := strings.ToLower(line)
		if strings.Contains(low, "version") {
			fields := strings.Fields(line)
			for i, f := range fields {
				if strings.EqualFold(f, "version") && i+1 < len(fields) {
					return strings.TrimPrefix(fields[i+1], "v")
				}
			}
		}
	}
	return ""
}

func wantSingBoxVersion() string {
	return strings.TrimPrefix(resolveSingBoxTag(), "v")
}

func singBoxNeedsInstall() bool {
	if _, err := os.Stat("/usr/local/bin/sing-box"); err != nil {
		return true
	}
	want := wantSingBoxVersion()
	if want == "" {
		return true
	}
	got := installedSingBoxVersion()
	if got == want {
		return false
	}
	if got == "" {
		// Unreadable version output — trust state if it already records this pin.
		st := stateVersion("singbox")
		if st == "v"+want || st == want {
			return false
		}
		return true
	}
	return true
}

// SingBoxAtPin is true when /usr/local/bin/sing-box reports the configured pin.
func SingBoxAtPin() bool {
	if _, err := os.Stat("/usr/local/bin/sing-box"); err != nil {
		return false
	}
	got := installedSingBoxVersion()
	want := wantSingBoxVersion()
	return got != "" && want != "" && got == want
}

func InstallSingBox() error {
	_ = aptInstall("curl", "tar", "openssl", "ca-certificates")
	binDir := "/usr/local/bin"
	confDir := "/usr/local/etc/sing-box"
	_ = os.MkdirAll(confDir, 0o755)
	_ = os.MkdirAll("/etc/sing-box/certs", 0o755)

	tag := resolveSingBoxTag()
	fmt.Fprintln(os.Stderr, "sing-box pin:", tag)
	binaryUpdated := false
	if !singBoxNeedsInstall() && stateVersion("singbox") == tag {
		fmt.Fprintf(os.Stderr, "sing-box %s already installed — skip download\n", tag)
		goto afterBin
	}
	if got := installedSingBoxVersion(); got != "" && got != wantSingBoxVersion() {
		fmt.Fprintf(os.Stderr, "sing-box upgrade %s → %s\n", got, wantSingBoxVersion())
	}
	if err := downloadSingBoxVersion(binDir, tag); err != nil {
		return err
	}
	binaryUpdated = true
	writeStateVersion("singbox", tag)
	_ = os.MkdirAll("/etc/netductor/addons", 0o755)
	_ = os.WriteFile("/etc/netductor/addons/singbox.tag", []byte(tag+"\n"), 0o644)
afterBin:
	shortID := readSecret("singbox_short_id")
	if shortID == "" {
		shortID = randomHex(8)
		_ = writeSecret("singbox_short_id", shortID)
	}
	priv := readSecret("singbox_reality_private")
	pub := readSecret("singbox_reality_public")
	if priv == "" {
		out, err := exec.Command(filepath.Join(binDir, "sing-box"), "generate", "reality-keypair").Output()
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(out), "\n") {
			f := strings.Fields(line)
			if len(f) >= 2 && strings.Contains(f[0], "Private") {
				priv = f[len(f)-1]
			}
			if len(f) >= 2 && strings.Contains(f[0], "Public") {
				pub = f[len(f)-1]
			}
		}
		_ = writeSecret("singbox_reality_private", priv)
		_ = writeSecret("singbox_reality_public", pub)
	}
	sni := env("SINGBOX_REALITY_SNI", "")
	if sni == "" {
		sni = readSecret("singbox_reality_sni")
	}
	if sni == "" {
		sni = ndconfig.DefaultSNI()
	}
	_ = writeSecret("singbox_reality_sni", sni)
	cfgPath := filepath.Join(confDir, "config.json")
	if _, err := os.Stat(cfgPath); err == nil {
		// Existing deploy: binary pin refresh must NOT rewrite primary/secondary config.
		fmt.Fprintln(os.Stderr, "sing-box config present — skip ApplyConfig (use: netductor vpn apply)")
	} else {
		if err := vpn.EnsureDirs(); err != nil {
			return err
		}
		if err := vpn.ApplyConfig(); err != nil {
			// first install may fail without users — write empty template
			_ = writeEmptySingBox(confDir, priv, shortID, sni)
		}
	}
	unit := `[Unit]
Description=sing-box (Netductor)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/sing-box run -c /usr/local/etc/sing-box/config.json
Restart=on-failure
RestartSec=3
LimitNOFILE=1048576
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE

[Install]
WantedBy=multi-user.target
`
	if err := writeUnit("sing-box.service", unit); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(confDir, "config.json")); err == nil && !binaryUpdated {
		// Config + binary already OK: do not restart live plane. Still start once if inactive (first boot).
		if out, err := exec.Command("systemctl", "is-active", "sing-box").Output(); err == nil && strings.TrimSpace(string(out)) == "active" {
			fmt.Fprintln(os.Stderr, "sing-box unit refreshed — skip restart (active, no binary change)")
			return nil
		}
		fmt.Fprintln(os.Stderr, "sing-box inactive — enableStart without binary change")
	}
	return enableStart("sing-box")
}

func downloadSingBoxVersion(dest, tag string) error {
	a := arch()
	url := fmt.Sprintf("https://github.com/SagerNet/sing-box/releases/download/%s/sing-box-%s-linux-%s.tar.gz", tag, strings.TrimPrefix(tag, "v"), a)
	tmp, err := os.MkdirTemp("", "sb-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	tgz := filepath.Join(tmp, "sb.tgz")
	if err := httpDownload(url, tgz); err != nil {
		return err
	}
	// Enforce SHA: env override, else embedded pin when tag matches upstream pin.
	want := strings.TrimSpace(os.Getenv("NETDUCTOR_SINGBOX_SHA256"))
	if want == "" {
		ver := strings.TrimPrefix(tag, "v")
		if ver == upstream.SingBoxPinnedVersion {
			sbArch := a
			if a == "arm" {
				sbArch = "armv7"
			}
			want = upstream.SingBoxSHA(sbArch)
		}
	}
	got, err := fileSHA256Hex(tgz)
	if err != nil {
		return err
	}
	if want == "" {
		return fmt.Errorf("sing-box tarball SHA pin missing for tag %s — set NETDUCTOR_SINGBOX_SHA256 or use pinned v%s", tag, upstream.SingBoxPinnedVersion)
	}
	if !upstream.MatchSHA(got, want) {
		return fmt.Errorf("sing-box tarball SHA mismatch got=%s want=%s", got, want)
	}
	fmt.Fprintln(os.Stderr, "sing-box tarball sha256 ok:", got)
	if err := run("tar", "-xzf", tgz, "-C", tmp); err != nil {
		return err
	}
	src := filepath.Join(tmp, fmt.Sprintf("sing-box-%s-linux-%s", strings.TrimPrefix(tag, "v"), a), "sing-box")
	return run("install", "-m", "755", src, filepath.Join(dest, "sing-box"))
}

func writeEmptySingBox(confDir, priv, sid, sni string) error {
	cfg := map[string]any{
		"log": map[string]any{"level": "info", "timestamp": true},
		"inbounds": []any{
			map[string]any{
				"type": "vless", "tag": "vless-reality", "listen": "::", "listen_port": 443,
				"users": []any{},
				"tls": map[string]any{
					"enabled": true, "server_name": sni,
					"reality": map[string]any{
						"enabled":     true,
						"handshake":   map[string]any{"server": sni, "server_port": 443},
						"private_key": priv, "short_id": []string{sid},
					},
				},
			},
		},
		"outbounds": []any{map[string]any{"type": "direct", "tag": "direct"}},
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return os.WriteFile(filepath.Join(confDir, "config.json"), append(b, '\n'), 0o600)
}


func httpDownload(rawURL, dest string) error {
	return download.Get(rawURL, dest, download.Options{
		MaxBytes:  512 << 20,
		UserAgent: "netductor-install",
	})
}

func randomHex(n int) string {
	if n <= 0 {
		n = 8
	}
	b := make([]byte, n)
	f, err := os.Open("/dev/urandom")
	if err != nil {
		return "abcd1234abcd1234"[:n]
	}
	defer f.Close()
	if _, err := io.ReadFull(f, b); err != nil {
		return "abcd1234abcd1234"[:n]
	}
	const hexdigits = "0123456789abcdef"
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		out[i] = hexdigits[int(b[i])%16]
	}
	return string(out)
}

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func fileSHA256Hex(path string) (string, error) {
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
