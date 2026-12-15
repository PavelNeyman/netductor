// Package sbpin: durable journal for async sing-box pin installs (primary TG + secondary agent).
package sbpin

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const StatePath = "/var/lib/netductor/install-singbox-state.json"

// MaxRunning age after which a stuck "running" entry becomes failed (only when no local work).
const MaxRunning = 20 * time.Minute

var (
	ErrPendingDelivery = errors.New("previous install result not delivered yet")
	ErrAlreadyRunning  = errors.New("install already in progress")
)

type State struct {
	Status string `json:"status"` // running | done | failed
	OK     bool   `json:"ok"`
	Log    string `json:"log"`
	TS     int64  `json:"ts"`
	Gen    uint64 `json:"gen"` // monotonic; Ack only if Gen matches
}

var mu sync.Mutex
var genCounter uint64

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

func nextGen() uint64 {
	// Caller must hold mu.
	if st, ok := read(); ok && st.Gen >= genCounter {
		genCounter = st.Gen
	}
	genCounter++
	return genCounter
}

// MarkRunning starts a journal entry. Refuses if an undelivered done/failed exists (M1).
func MarkRunning(log string) error {
	mu.Lock()
	defer mu.Unlock()
	st, ok := read()
	if ok && (st.Status == "done" || st.Status == "failed") {
		return ErrPendingDelivery
	}
	if ok && st.Status == "running" {
		return ErrAlreadyRunning
	}
	g := nextGen()
	return write(State{Status: "running", Log: log, Gen: g})
}

// MarkDone stores final outcome. Does not clear — consumer peeks then acks matching Gen.
func MarkDone(ok bool, log string) error {
	mu.Lock()
	defer mu.Unlock()
	st, _ := read()
	status := "failed"
	if ok {
		status = "done"
	}
	g := st.Gen
	if g == 0 {
		g = nextGen()
	}
	return write(State{Status: status, OK: ok, Log: log, Gen: g})
}

// PeekFinished returns a finished entry without clearing.
func PeekFinished() (State, bool) {
	mu.Lock()
	defer mu.Unlock()
	st, ok := read()
	if !ok || (st.Status != "done" && st.Status != "failed") {
		return State{}, false
	}
	return st, true
}

// AckFinished removes a finished journal only if Gen still matches (M2 race-safe).
func AckFinished(expect State) bool {
	mu.Lock()
	defer mu.Unlock()
	st, ok := read()
	if !ok {
		return true
	}
	if st.Status != "done" && st.Status != "failed" {
		return false
	}
	if expect.Gen != 0 && st.Gen != expect.Gen {
		return false // superseded by newer outcome
	}
	if expect.Gen == 0 && (st.TS != expect.TS || st.Status != expect.Status || st.OK != expect.OK) {
		return false
	}
	Clear()
	return true
}

// IsRunning reports whether an install is in progress.
func IsRunning() bool {
	mu.Lock()
	defer mu.Unlock()
	st, ok := read()
	return ok && st.Status == "running"
}

// RecoverInterrupted turns still-running into failed (process restart).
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

// ExpireRunning converts stale running → failed. Call only when no local install goroutine is active.
func ExpireRunning() {
	mu.Lock()
	defer mu.Unlock()
	st, ok := read()
	if !ok || st.Status != "running" {
		return
	}
	if st.TS <= 0 {
		return
	}
	if time.Since(time.Unix(st.TS, 0)) < MaxRunning {
		return
	}
	st.Status = "failed"
	st.OK = false
	st.Log = strings.TrimSpace(st.Log + "\ntimeout: install exceeded "+MaxRunning.String())
	_ = write(st)
}
