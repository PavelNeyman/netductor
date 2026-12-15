package edgeagent

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/PavelNeyman/netductor/internal/upstream"
)

// EnsureSingBox places sing-box at dest (default /usr/sbin/sing-box).
// Uses upstream.SingBoxPinnedVersion + SHA map (same pin as primary/secondary).
func EnsureSingBox(dest string) (string, error) {
	if dest == "" {
		dest = "/usr/sbin/sing-box"
	}
	wantVer := strings.TrimPrefix(upstream.SingBoxPinnedVersion, "v")
	if p, err := exec.LookPath("sing-box"); err == nil {
		if ver := probeSingBoxVersion(p); ver == wantVer {
			return p, nil
		}
	}
	if st, err := os.Stat(dest); err == nil && !st.IsDir() {
		if ver := probeSingBoxVersion(dest); ver == wantVer {
			return dest, nil
		}
	}
	arch := runtime.GOARCH
	switch arch {
	case "arm":
		arch = "armv7"
	}
	tag := "v" + wantVer
	url := fmt.Sprintf("https://github.com/SagerNet/sing-box/releases/download/%s/sing-box-%s-linux-%s.tar.gz",
		tag, wantVer, arch)
	tmp, err := os.MkdirTemp("", "sb-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	tgz := filepath.Join(tmp, "sb.tgz")
	if err := downloadPinned(url, tgz); err != nil {
		return "", err
	}
	want := upstream.SingBoxSHA(arch)
	if want == "" {
		return "", fmt.Errorf("sing-box SHA pin missing for linux-%s", arch)
	}
	got, err := fileSHA256(tgz)
	if err != nil {
		return "", err
	}
	if !upstream.MatchSHA(got, want) {
		return "", fmt.Errorf("sing-box tarball SHA mismatch got=%s want=%s", got, want)
	}
	if out, err := exec.Command("tar", "-xzf", tgz, "-C", tmp).CombinedOutput(); err != nil {
		return "", fmt.Errorf("tar: %s %v", out, err)
	}
	var bin string
	_ = filepath.Walk(tmp, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() == "sing-box" {
			bin = path
		}
		return nil
	})
	if bin == "" {
		return "", fmt.Errorf("sing-box not in archive")
	}
	_ = os.MkdirAll(filepath.Dir(dest), 0o755)
	data, err := os.ReadFile(bin)
	if err != nil {
		return "", err
	}
	tmpDest := dest + ".new"
	if err := os.WriteFile(tmpDest, data, 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(tmpDest, dest); err != nil {
		_ = os.Remove(tmpDest)
		return "", err
	}
	return dest, nil
}

func probeSingBoxVersion(bin string) string {
	out, err := exec.Command(bin, "version").CombinedOutput()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		for i, f := range fields {
			if strings.EqualFold(f, "version") && i+1 < len(fields) {
				return strings.TrimPrefix(fields[i+1], "v")
			}
		}
	}
	return ""
}

func downloadPinned(rawURL, dest string) error {
	client := &http.Client{Timeout: 3 * time.Minute}
	resp, err := client.Get(rawURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d %s", resp.StatusCode, rawURL)
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	const max = 80 << 20
	n, err := io.Copy(f, io.LimitReader(resp.Body, max+1))
	if err != nil {
		return err
	}
	if n > max {
		return fmt.Errorf("sing-box archive too large")
	}
	return nil
}

func fileSHA256(path string) (string, error) {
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
