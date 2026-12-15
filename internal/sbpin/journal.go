// Package sbpin: durable journal for async sing-box pin installs (primary TG + secondary agent).
package sbpin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const StatePath = "/var/lib/netductor/install-singbox-state.json"

// MaxRunning age after which a stuck "running" entry becomes failed.
const MaxRunning = 20 * time.Minute

type State struct {
	Status string `json:"status"` // running | done | failed
	OK     bool   `json:"ok"`
	Log    string `json:"log"`
	TS     int64  `json:"ts"`
}

var mu sync.Mutex

func write(st State) error {
	st.TS = time.Now().Unix()
	if err := os.MkdirAll(filepath.Dir(StatePath), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp := StatePath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, StatePath)
}

func read() (State, bool) {
	b, err := os.ReadFile(StatePath)
	if err != nil {
		return State{}, false
	}
	var st State
	if json.Unmarshal(b, &st) != nil || st.Status == "" {
		return State{}, false
	}
	return st, true
}

func Clear() {
	_ = os.Remove(StatePath)
}

// MarkRunning starts a journal entry. Call before background work.
func MarkRunning(log string) error {
	mu.Lock()
	defer mu.Unlock()
	return write(State{Status: "running", Log: log})
}

// MarkDone stores final outcome (done/failed). Does not clear — consumer peeks then clears after ack.
func MarkDone(ok bool, log string) error {
	mu.Lock()
	defer mu.Unlock()
	status := "failed"
	if ok {
		status = "done"
	}
	return write(State{Status: status, OK: ok, Log: log})
}

// PeekFinished returns a finished entry without clearing (M1: clear only after successful delivery).
func PeekFinished() (State, bool) {
	mu.Lock()
	defer mu.Unlock()
	ExpireRunningLocked()
	st, ok := read()
	if !ok || (st.Status != "done" && st.Status != "failed") {
		return State{}, false
	}
	return st, true
}

// AckFinished removes a finished journal after successful report/notify.
func AckFinished() {
	mu.Lock()
	defer mu.Unlock()
	st, ok := read()
	if !ok {
		return
	}
	if st.Status == "done" || st.Status == "failed" {
		Clear()
	}
}

// IsRunning reports whether an install is in progress (after TTL expiry check).
func IsRunning() bool {
	mu.Lock()
	defer mu.Unlock()
	ExpireRunningLocked()
	st, ok := read()
	return ok && st.Status == "running"
}

// RecoverInterrupted turns still-running into failed (agent/bot process restart).
func RecoverInterrupted() {
	mu.Lock()
	defer mu.Unlock()
	st, ok := read()
	if !ok || st.Status != "running" {
		return
	}
	st.Status = "failed"
	st.OK = false
	st.Log = strings.TrimSpace(st.Log + "\ninterrupted: process restarted mid-install")
	_ = write(st)
}

// ExpireRunningLocked converts stale running → failed. Caller must hold mu.
func ExpireRunningLocked() {
	st, ok := read()
	if !ok || st.Status != "running" {
		return
	}
	if st.TS <= 0 {
		return
	}
	age := time.Since(time.Unix(st.TS, 0))
	if age < MaxRunning {
		return
	}
	st.Status = "failed"
	st.OK = false
	st.Log = strings.TrimSpace(st.Log + "\ntimeout: install exceeded "+MaxRunning.String())
	_ = write(st)
}

// ExpireRunning is the exported TTL check for ticks.
func ExpireRunning() {
	mu.Lock()
	defer mu.Unlock()
	ExpireRunningLocked()
}
