package main

import (
	"encoding/json"
	"net/http"

	"github.com/PavelNeyman/netductor/internal/stack"
)

func registerStackAPI(mux *http.ServeMux) {
	mux.HandleFunc("/api/stack/preflight", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		if !requireSession(w, r) {
			return
		}
		tag := r.URL.Query().Get("tag")
		if tag == "" {
			tag = r.URL.Query().Get("version")
		}
		pf := stack.Preflight(tag)
		code := 200
		if !pf.OK {
			code = 409
		}
		writeJSON(w, code, pf)
	})
	mux.HandleFunc("/api/stack/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		if !requireSession(w, r) {
			return
		}
		writeJSON(w, 200, stack.Collect())
	})
	mux.HandleFunc("/api/stack/apply", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		if !requireSession(w, r) {
			return
		}
		var body struct {
			Version string `json:"version"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		// Never apply in-process — restarting api mid-handler races and orphans locks.
		if err := stack.ScheduleApply(body.Version); err != nil {
			writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		// Empty version schedules latest (resolved inside ScheduleApply).
		writeJSON(w, 200, map[string]any{"ok": true, "scheduled": true, "version": body.Version, "note": "empty version means latest release"})
	})
	mux.HandleFunc("/api/stack/rollback", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		if !requireSession(w, r) {
			return
		}
		if err := stack.Rollback(); err != nil {
			writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "status": stack.Collect()})
	})
	mux.HandleFunc("/api/stack/watchdog", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		if !requireSession(w, r) {
			return
		}
		stack.WatchdogOnce()
		writeJSON(w, 200, map[string]any{"ok": true, "status": stack.Collect()})
	})
}
