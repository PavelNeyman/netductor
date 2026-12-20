# Full code review (living)

Repository-wide functional/security review. **Only real defects and intentional risk notes** — not style nits.

- Started: 2026-12-20
- Tip at start of iter 1–2: `ddfa1ca` (main); shipped release often lags (e.g. **v0.9.796**)
- Scope: ~813 `.go` files under `cmd/` + `internal/`; not a line-by-line audit of every helper

**Status legend:** OPEN · FIXED (commit) · BY DESIGN · WONTFIX · VERIFY

---

## Iteration 1 — surface scan (2026-12-20)

### Method
Dangerous-pattern scan (`bash -c`, auth skips, `InsecureSkipVerify`, edge/mTLS ports), package inventory, spot-read of stack/fleet, secondary download, TG apply, upgrade floors, sub tokens.

### Critical
None found on this pass (assuming edge-plane + TG admin configured as designed).

### High

| ID | Area | Finding | Status |
|----|------|---------|--------|
| **H1** | `cmd/netductor-tg/widget_core.go` | Widget auth: `admin != 0 && q.From.ID != 0 && q.From.ID != admin` — **From.ID == 0 skips deny**. Classic callbacks deny any non-admin more strictly. | OPEN |
| **H2** | `cmd/netductor-agent/build_role.go` | `bash -lc "cd '"+workDir+"'…"` / `cd '"+src+"'…` — shell + string concat. Paths currently from `MkdirTemp` (low practical risk); pattern is still injection-prone if inputs ever widen. Prefer `exec.Command` without shell. | OPEN |

### Medium

| ID | Area | Finding | Status |
|----|------|---------|--------|
| **M1** | Fleet / TG Apply | Offline secondary → prepare/queue fails. TG has no control-only without CLI `--control-only`. | BY DESIGN |
| **M2** | Pin after commit | On-disk `netductor install singbox-bin` is correct; rare mid-apply partial binary. | BY DESIGN / residual |
| **M3** | Firewall edge plane | `:8789` ALLOW Anywhere when edge-plane-public — intentional travel NAT; rely on mTLS + enroll→pending. | BY DESIGN (VERIFY app layer) |
| **M4** | TLS | `InsecureSkipVerify` in Tapo, local probes, DPI check — not control-plane admin API. | BY DESIGN |
| **M5** | Release lag | Main has one-button fleet Apply, debounce-after-success, secondary pure-Go download; **v0.9.796 may not**. | OPS |

### Low

| ID | Finding | Status |
|----|---------|--------|
| **L1** | Large `internal/` surface + classic/widget dual UI — maintenance cost | OPEN (debt) |
| **L2** | Dead i18n / LAB labels residual | mostly FIXED in `ddfa1ca` |
| **L3** | Soft-ignored ufw/systemctl errors reduce diagnosis | OPEN |
| **L4** | `build_role` shell — same as H2 | → H2 |

### Positive (iter 1)
- Sub tokens: long random, rotate/revoke/prune + tests
- Upgrade `min_from` nested path + tests (historical BUG-1)
- `ScheduleApply`: tag as `$1`, not shell-interpolated
- Edge enroll rate limit + recovery codes + approve gate
- Secondary upgrade requires SHA256SUMS; stage-first; Go HTTPS download on main
- CLI `--dry-run` on edge/secondary destructive ops
- Classic TG admin gate on callbacks

---

## Iteration 2 — API / edge / TG destructive / VPN gen (2026-12-20)

### Method
Read `withSecurity`, `requireSession`, edge enroll token issuance, secondary mTLS peer checks, widget `ConfirmTarget` for revoke/format, VPN clientcfg migration tests, backup_pull ack notes.

### High

| ID | Area | Finding | Status |
|----|------|---------|--------|
| **H3** | TG user revoke/format | `y_rv` / `y_fmt` use `ConfirmTarget` bound at prompt. | FIXED |
| **H4** | TG edge revoke/delete | `y_edge_rev` / `y_edge_del` use **live `focus`**, not `ConfirmTarget`. Open card B after confirm UI for A → can revoke/delete **B**. Same class as historical TOCTOU. | OPEN |

### Medium

| ID | Area | Finding | Status |
|----|------|---------|--------|
| **M6** | `withSecurity` | Headers + body size only — **not** auth. Auth is per-handler (`requireSession`, peer CN, enroll token). Correct split; easy to forget `requireSession` on a new mux route. | VERIFY on new routes |
| **M7** | Edge enroll | Bootstrap alone does not yield personal device token (comments H-1/R-05). Token pickup: recovery path or approved + client cert CN `netductor-agent-<id>`. Matches intended model. | BY DESIGN |
| **M8** | Enroll + `RestrictAgentMTLSToIP` | First-contact IP pin — conflicts with **dynamic office NAT** discussed operationally; edge-plane-public mitigates. Dual model must stay documented. | BY DESIGN / DOC |
| **M9** | VPN clientcfg | Tests assert no `independent_cache`, no legacy inbound sniff, no block outbound; secondary builders set `default_domain_resolver`. Residual deprecation risk only if server configs lag generators. | VERIFY on live P/S |
| **M10** | Backup offsite | Historical flaky ack during apply; agent keeps lastDone for retry; post-apply backup_pull. Race under API restart still possible. | OPEN residual |

### Low

| ID | Finding | Status |
|----|---------|--------|
| **L5** | Widget dual path preserves `ConfirmTarget` across paint — good | OK |
| **L6** | `inc1h` may send photo+document (noise) | OPEN cosmetic |
| **L7** | VERSION file still `0.9.796` while main tip is ahead — release process lag | OPS |

### Positive (iter 2)
- Destructive widget confirms use **ConfirmTarget**, not live Focus
- Edge enroll token rules explicit and conservative
- mTLS secondary/edge CN checks present on agent routes
- Client subscription/config migration covered by unit tests

---

## Open priority backlog

1. **H1** — widget reject `From.ID == 0` when admin set  
2. **H2** — remove shell from `build_role` extract/build  
3. **H4** — `y_edge_rev` / `y_edge_del` bind `ConfirmTarget` (same as `y_rv`)  
4. **M10** — harden backup_pull ack under API flap (if still reproduced)  
5. **M6** — checklist: every new `/api/*` mutation has session or peer auth  
6. Ship **release > 0.9.796** for fleet Apply UI + secondary download + pin fixes  

---

## Iteration 3 — remaining y_* + edge destructive (2026-12-20)

### Method
Enumerate all `case "y_*"` in `cmd/netductor-tg`; check ConfirmTarget vs Focus.

### Findings
| Handler | Binding | Status |
|---------|---------|--------|
| y_rv | ConfirmTarget | OK |
| y_fmt | ConfirmTarget | OK |
| y_rst | BackupName one-shot | OK |
| y_rb | ConfirmTarget / RebootTarget / Focus fallback | OK-ish (prefer no Focus fallback) |
| y_rbk | stack rollback (no target) | OK |
| **y_edge_rev** | **focus at tap** | **H4 OPEN** |
| **y_edge_del** | **focus at tap** | **H4 OPEN** |

### Iteration log

| Iter | Date | Focus | Tip |
|------|------|--------|-----|
| 1 | 2026-12-20 | Surface scan, stack/TG apply, secondary download | ddfa1ca |
| 2 | 2026-12-20 | API security model, enroll, TG confirm, VPN gen | ddfa1ca |
| 3 | 2026-12-20 | y_* confirm binding audit | 8cabe2f |
| 4 | (next) | Firewall post-apply, backup race, secondary cmd allowlist, API route auth sample | |

