package stack

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/PavelNeyman/netductor/internal/paths"
	"github.com/PavelNeyman/netductor/internal/secondary"
	ndupdate "github.com/PavelNeyman/netductor/internal/update"
)

// Fleet prepare (Phase A): download+verify into stage dirs; never replace live binaries.
// See docs/PLAN-UNIFIED-UPGRADE-2026-12.md.

const (
	ReadyStateReady    = "ready"
	ReadyStateFailed   = "failed"
	ReadyStateDownload = "downloading"
	readyTTLDefault    = 2 * time.Hour
)

// ReadyManifest is persisted as stage/<tag>/ready.json on each node.
type ReadyManifest struct {
	Tag    string            `json:"tag"`
	Role   string            `json:"role"` // control | egress
	State  string            `json:"state"`
	Paths  map[string]string `json:"paths"` // relative name → sha256
	TS     string            `json:"ts"`
	Error  string            `json:"error,omitempty"`
	SHA_OK bool              `json:"sha_ok"`
}

// NormalizeTag ensures leading v and trims space.
func NormalizeTag(tag string) string {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return ""
	}
	if !strings.HasPrefix(tag, "v") {
		tag = "v" + tag
	}
	return tag
}

// StageDir is /var/lib/netductor/stage/vX.Y.Z
func StageDir(tag string) string {
	tag = NormalizeTag(tag)
	return filepath.Join(paths.StateDir(), "stage", tag)
}

func readyPath(tag string) string {
	return filepath.Join(StageDir(tag), "ready.json")
}

// WriteReady persists ready.json under the stage dir.
func WriteReady(m ReadyManifest) error {
	m.Tag = NormalizeTag(m.Tag)
	if m.TS == "" {
		m.TS = time.Now().UTC().Format(time.RFC3339)
	}
	dir := StageDir(m.Tag)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := readyPath(m.Tag) + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, readyPath(m.Tag))
}

// ReadReady loads ready.json if present.
func ReadReady(tag string) (ReadyManifest, error) {
	var m ReadyManifest
	b, err := os.ReadFile(readyPath(tag))
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, err
	}
	return m, nil
}

// ReadyFresh reports whether local ready.json is Ready for tag within TTL.
func ReadyFresh(tag string, ttl time.Duration) bool {
	if ttl <= 0 {
		ttl = readyTTLDefault
	}
	m, err := ReadReady(tag)
	if err != nil {
		return false
	}
	if m.State != ReadyStateReady || !m.SHA_OK {
		return false
	}
	if NormalizeTag(m.Tag) != NormalizeTag(tag) {
		return false
	}
	ts, err := time.Parse(time.RFC3339, m.TS)
	if err != nil {
		return false
	}
	return time.Since(ts) <= ttl
}

// PrepareLocal downloads control-plane assets (node+tg) into stage without installing.
// Idempotent when already ReadyFresh for the same tag.
func PrepareLocal(tag string) (ReadyManifest, error) {
	tag = NormalizeTag(tag)
	if tag == "" {
		return ReadyManifest{}, fmt.Errorf("empty tag")
	}
	if ReadyFresh(tag, readyTTLDefault) {
		m, _ := ReadReady(tag)
		return m, nil
	}
	dir := StageDir(tag)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ReadyManifest{}, err
	}
	m := ReadyManifest{
		Tag:   tag,
		Role:  "control",
		State: ReadyStateDownload,
		Paths: map[string]string{},
		TS:    time.Now().UTC().Format(time.RFC3339),
	}
	_ = WriteReady(m)

	nodeStage := filepath.Join(dir, "netductor")
	tgStage := filepath.Join(dir, "netductor-tg")
	if err := ndupdate.DownloadReleaseAsset(tag, "node", nodeStage); err != nil {
		m.State = ReadyStateFailed
		m.Error = "node: " + err.Error()
		m.SHA_OK = false
		_ = WriteReady(m)
		return m, fmt.Errorf("prepare node: %w", err)
	}
	if err := ndupdate.DownloadReleaseAsset(tag, "tg", tgStage); err != nil {
		m.State = ReadyStateFailed
		m.Error = "tg: " + err.Error()
		m.SHA_OK = false
		_ = WriteReady(m)
		return m, fmt.Errorf("prepare tg: %w", err)
	}
	// DownloadReleaseAsset verified against SUMS; record live file hashes for stage contract.
	for name, path := range map[string]string{"netductor": nodeStage, "netductor-tg": tgStage} {
		sum, err := fileSHA256Hex(path)
		if err != nil {
			m.State = ReadyStateFailed
			m.Error = name + " hash: " + err.Error()
			m.SHA_OK = false
			_ = WriteReady(m)
			return m, fmt.Errorf("prepare hash %s: %w", name, err)
		}
		m.Paths[name] = sum
	}
	m.State = ReadyStateReady
	m.SHA_OK = true
	m.Error = ""
	m.TS = time.Now().UTC().Format(time.RFC3339)
	if err := WriteReady(m); err != nil {
		return m, err
	}
	if n := PruneStages(tag, 48*time.Hour); n > 0 {
		fmt.Fprintf(os.Stderr, "stage prune: removed %d old stage dir(s)\n", n)
	}
	return m, nil
}

// PrepareReport is fleet-level prepare status.
type PrepareReport struct {
	Tag      string            `json:"tag"`
	OK       bool              `json:"ok"`
	QueuedAt  time.Time         `json:"-"` // wall clock when cmds were enqueued (stale LastCmd filter)
	QueuedIDs []string          `json:"queued_ids,omitempty"`
	Local    ReadyManifest     `json:"local"`
	Targets  []PrepareTarget   `json:"targets"`
	Detail   string            `json:"detail,omitempty"`
}

// PrepareTarget is one egress prepare outcome as seen from control.
type PrepareTarget struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Online bool   `json:"online"`
	Queued bool   `json:"queued"`
	State  string `json:"state"` // pending|ready|failed|offline|unknown
	Log    string `json:"log,omitempty"`
}

// PrepareFleetStrict: local prepare + queue prepare:vX on all online secondaries.
// Does not wait for egress completion (caller may WaitPrepareEgress).
func PrepareFleetStrict(tag string) (PrepareReport, error) {
	tag = NormalizeTag(tag)
	rep := PrepareReport{Tag: tag, OK: true}
	if tag == "" {
		rep.OK = false
		rep.Detail = "empty tag"
		return rep, fmt.Errorf("empty tag")
	}

	// Strict: every registered secondary must be online before we stage anything fleet-wide.
	devs := secondary.List()
	offline := []string{}
	for _, d := range devs {
		on := secondary.Online(d, 2*time.Minute)
		t := PrepareTarget{ID: d.ID, Name: d.Name, Online: on, State: "pending"}
		if !on {
			t.State = "offline"
			offline = append(offline, d.ID)
		}
		rep.Targets = append(rep.Targets, t)
	}
	if len(offline) > 0 {
		rep.OK = false
		rep.Detail = "strict: offline secondaries: " + strings.Join(offline, ",")
		return rep, fmt.Errorf("%s", rep.Detail)
	}

	local, err := PrepareLocal(tag)
	rep.Local = local
	if err != nil {
		rep.OK = false
		rep.Detail = err.Error()
		return rep, err
	}

	cmd := "prepare:" + strings.TrimPrefix(tag, "v")
	// Clock skew: accept reports slightly before local enqueue time.
	rep.QueuedAt = time.Now().UTC().Add(-2 * time.Second)
	for i := range rep.Targets {
		id := rep.Targets[i].ID
		if err := secondary.EnqueueCmd(id, cmd); err != nil {
			rep.Targets[i].State = "failed"
			rep.Targets[i].Log = err.Error()
			rep.OK = false
			rep.Detail = "enqueue " + id + ": " + err.Error()
			return rep, fmt.Errorf("enqueue prepare on %s: %w", id, err)
		}
		rep.Targets[i].Queued = true
		rep.Targets[i].State = "pending"
		rep.QueuedIDs = append(rep.QueuedIDs, id)
	}
	rep.Detail = "local ready; prepare queued on " + fmt.Sprintf("%d", len(rep.QueuedIDs)) + " secondary(ies)"
	return rep, nil
}

// WaitPrepareEgress polls until every ID in expectIDs reports prepare ready or timeout.
// expectIDs from PrepareFleetStrict.QueuedIDs; empty means no secondaries (ok).
func WaitPrepareEgress(tag string, timeout time.Duration, after time.Time, expectIDs []string) (PrepareReport, error) {
	tag = NormalizeTag(tag)
	ver := strings.TrimPrefix(tag, "v")
	cmdPrefix := "prepare:" + ver
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	rep := PrepareReport{Tag: tag, OK: true, QueuedAt: after, QueuedIDs: append([]string{}, expectIDs...)}
	if m, err := ReadReady(tag); err == nil {
		rep.Local = m
	}
	if len(expectIDs) == 0 {
		rep.Detail = "no secondaries to wait"
		return rep, nil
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
		rep.Targets = nil
		anyFail := false
		pending := 0
		readyN := 0
		for id := range want {
			d, ok := byID[id]
			pt := PrepareTarget{ID: id, Online: ok && secondary.Online(d, 2*time.Minute)}
			if ok {
				pt.Name = d.Name
			}
			if !ok {
				pt.State = "pending"
				pending++
				rep.Targets = append(rep.Targets, pt)
				continue
			}
			lc := strings.TrimSpace(d.LastCmd)
			fresh := after.IsZero() || !d.LastCmdAt.Before(after)
			if fresh && (lc == cmdPrefix || strings.HasPrefix(lc, cmdPrefix)) {
				log := d.LastCmdLog
				okLog := strings.Contains(log, "prepare ready") || strings.Contains(log, "state=ready")
				if d.LastCmdOK && okLog {
					pt.State = ReadyStateReady
					pt.Log = trimLog(log)
					readyN++
				} else if !d.LastCmdOK {
					pt.State = ReadyStateFailed
					pt.Log = trimLog(log)
					anyFail = true
				} else {
					pt.State = "pending"
					pending++
				}
			} else {
				pt.State = "pending"
				pending++
			}
			rep.Targets = append(rep.Targets, pt)
		}
		if anyFail {
			rep.OK = false
			rep.Detail = "one or more secondaries failed prepare"
			return rep, fmt.Errorf("%s", rep.Detail)
		}
		if pending == 0 && readyN == len(want) {
			rep.OK = true
			rep.Detail = "all queued secondaries prepare ready"
			return rep, nil
		}
		if time.Now().After(deadline) {
			rep.OK = false
			rep.Detail = fmt.Sprintf("timeout waiting prepare (pending=%d ready=%d expected=%d)", pending, readyN, len(want))
			return rep, fmt.Errorf("%s", rep.Detail)
		}
		time.Sleep(5 * time.Second)
	}
}


func trimLog(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 800 {
		return s[len(s)-800:]
	}
	return s
}

// CollectPrepareStatus is a one-shot view without queueing.
func CollectPrepareStatus(tag string) PrepareReport {
	tag = NormalizeTag(tag)
	rep := PrepareReport{Tag: tag, OK: true}
	if m, err := ReadReady(tag); err == nil {
		rep.Local = m
		if m.State != ReadyStateReady {
			rep.OK = false
		}
	} else {
		rep.Local = ReadyManifest{Tag: tag, State: "absent"}
		rep.OK = false
	}
	ver := strings.TrimPrefix(tag, "v")
	cmdPrefix := "prepare:" + ver
	for _, d := range secondary.List() {
		t := PrepareTarget{ID: d.ID, Name: d.Name, Online: secondary.Online(d, 2*time.Minute), State: "unknown"}
		if strings.HasPrefix(strings.TrimSpace(d.LastCmd), cmdPrefix) {
			if d.LastCmdOK {
				t.State = ReadyStateReady
			} else {
				t.State = ReadyStateFailed
				rep.OK = false
			}
			t.Log = trimLog(d.LastCmdLog)
		} else if !t.Online {
			t.State = "offline"
			rep.OK = false
		}
		rep.Targets = append(rep.Targets, t)
	}
	return rep
}

// PruneStages removes stage directories older than maxAge, always keeping keepTag if non-empty.
func PruneStages(keepTag string, maxAge time.Duration) (removed int) {
	keepTag = NormalizeTag(keepTag)
	if maxAge <= 0 {
		maxAge = 48 * time.Hour
	}
	root := filepath.Join(paths.StateDir(), "stage")
	ents, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if keepTag != "" && name == keepTag {
			continue
		}
		p := filepath.Join(root, name)
		st, err := os.Stat(p)
		if err != nil {
			continue
		}
		if time.Since(st.ModTime()) > maxAge {
			if os.RemoveAll(p) == nil {
				removed++
			}
		}
	}
	return removed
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
