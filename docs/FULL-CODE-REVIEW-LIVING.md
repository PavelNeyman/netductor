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

1. ~~H5/H6~~ **fixed** 2026-12-20  
2. ~~H4~~ **fixed**  
3. ~~H1~~ **fixed**  
4. ~~H2~~ **fixed**  
5. ~~M69~~ **fixed**; ~~M48/M49/M20~~ **fixed**; M21 verified fail-closed  
6. ~~M24~~ **fixed** 2026-12-20 (PARTIAL + visible default + reconcile)  
7. **M51** — broader CLI dry-run parity (partial: vpn apply has dry-run)  
8. **M10/M15** — backup ack residual  
9. Ship **release > 0.9.796** with these fixes  

See **Iteration 14** + **Fix batch 2026-12-20**.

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
| 4 | 2026-12-20 | API auth vs mTLS single mux, firewall, secondary cmds | e44b640 |
| 5 | 2026-12-20 | uplink-AB, channels, edge agent version | 9311d02 |
| 6 | 2026-12-20 | edge provision, guest, SSH harden, integrity | 09b4540 |
| 7 | 2026-12-20 (partial) | NVR clip token, notify | 09b4540 |
| 8 | 2026-12-20 | git ship, canary/policy, secondary recovery | 90489c0 |
| 9 | 2026-12-20 | migrate, release, registry, jobs, smoke, onboard | dfd6f84 |
| 10 | 2026-12-20 | DNS/blocky, svcpaths, metrics, cleanup | b2baa4a |
| 11 | 2026-12-20 | TG classic, CLI dry-run, doctor/heal | 5c34e44 |
| 12 | 2026-12-20 | session, paths, statefile, httpx | 7621cbe |
| 13 | 2026-12-20 | widget residual H1/H4, enroll DMZ | 0b42a4f |
| 14 | 2026-12-20 | Rollup open H/M + coverage map | ea9cc8e |
| 15 | 2026-12-20 | fleet races, secondary cmd, VPN 1.14 markers | be8cc89 |
| 16 | (optional) | Stop or re-open on request | |

---

## Iteration 4 — API auth vs mTLS, firewall, secondary cmds (2026-12-20)

### Method
- Inventory `HandleFunc` vs `requireSession`
- Read `mtls.ServerTLSConfig` (`RequireAndVerifyClientCert` + revoke check)
- Confirm single mux for agent + session routes (`buildAPIMux` / secondary serve)
- Secondary `allowedSecondaryCmd`; backup `lastDone` retry
- Firewall post-apply + edge-plane-public comments

### Critical / High

| ID | Area | Finding | Status |
|----|------|---------|--------|
| **H5** | API mux + aptguard / stack | **One mux** serves operator and agent planes. TLS requires **any** valid client cert (edge agent, secondary, …). Routes such as `/api/aptguard/apply`, `/api/aptguard/scan`, `/api/stack/watchdog`, `/api/stack/status` have **no `requireSession`**. A compromised **edge agent cert** can invoke **host aptguard apply** or watchdog on primary without operator session. Defense is only “agent certs are trusted like ops”. | OPEN |
| **H6** | `/api/stack/watchdog` | POST without session — same H5 class; mutates host via `stack.WatchdogOnce()`. | OPEN (subset H5) |

### Medium

| ID | Area | Finding | Status |
|----|------|---------|--------|
| **M11** | `/api/stack/status`, `/api/bot-status`, `/health` | Readable with any client cert; low sensitivity but expands agent recon. | OPEN / BY DESIGN soft |
| **M12** | `/api/session/issue` | **Loopback only** — correct for local token mint. | OK |
| **M13** | Build-host agent routes | Token bound to host; claim ignores client device_id — good. | OK |
| **M14** | Secondary cmd allowlist | Closed set + prefixes; `restart:` limited units. Queue requires control-side EnqueueCmd (session). | OK |
| **M15** | Backup pull | Agent keeps `lastDone` until heartbeat ack; install:singbox journal delivery — intentional anti-loss. Residual race under prolonged API down still possible. | residual → M10 |
| **M16** | Firewall post-apply | Verifies active + policy; edge-plane Anywhere accepted when flag/comment present. Matches travel-edge design; ops pain if flag/rules diverge (historical apply failures). | BY DESIGN + OPS |

### Low

| ID | Finding | Status |
|----|---------|--------|
| **L8** | Dual `/health` registrations in secondary register path vs serve.go — last wins; confusing | OPEN cosmetic |
| **L9** | aptguard responses use `http.Error` inconsistently vs `writeJSON` | OPEN |

### Positive (iter 4)
- Client cert required + revoke check on every connection
- Session issue locked to loopback
- Secondary command allowlist prevents arbitrary shell via queue
- Build-host token binding ignores spoofed device_id

### Updated open backlog (priority)

1. **H5/H6** — requireSession (or role-gated peer CN) on all host-mutating and sensitive operator routes; never rely on “has any client cert” alone  
2. **H1** — widget From.ID == 0  
3. **H2** — build_role shell  
4. **H4** — y_edge_rev / y_edge_del ConfirmTarget  
5. **M10/M15** — backup ack under API flap  
6. Release lag vs main

---

## Iteration 5 — VPN uplink-AB, channels alerts, edge agent (2026-12-20)

### Method
Spot-read `uplink_ab.go` / `secondary_box.go` WG shape, channel alert thresholds/tests, edge agent version fields.

### Findings

| ID | Area | Finding | Status |
|----|------|---------|--------|
| **M17** | uplink-AB WG | Primary WG material is under **`endpoints`** (`type: wireguard`), not invalid outbound peers — aligns with sing-box 1.12+. Secondary rewrite strips AB if `sing-box check` fails (safety net). | OK residual |
| **M18** | uplink-AB ufw | Best-effort `ufw allow` for AB ports; soft-ignore errors — can leave ports closed without hard fail. | OPEN soft |
| **M19** | Channels RTT | Sustained thresholds (C2 crit ≥1000ms ×3, face dial higher); tests for anti-single-sample flap. Historical TG noise was pre-threshold or different constants — current code is intentional. | BY DESIGN |
| **M20** | Edge agent version | Store accepts `agent`/`version` from heartbeat; no hard pin reject of old agent on enroll — old **0.9.401** can stay enrolled after control jumps (ops: upgrade edge separately). | OPEN product |

### Positive
- AB config self-heals off invalid secondary JSON via check+rewrite
- Channel alerts require sustained samples before crit/incident

### Iteration log addendum
| 5 | 2026-12-20 | uplink-AB, channels, edge agent version | 9311d02 |

---

## Iteration 6 — edge provision, guest, SSH harden, integrity (2026-12-20)

### Method
Read `internal/edge/plan.go` / `preset.go`, `internal/deploy/edge_run.go` order, `internal/edge/provision.go` harden scripts, `cmd/netductor-agent/guest_apply.go`, `internal/integrity.UpdateFileHashes`.

### Findings

| ID | Area | Finding | Status |
|----|------|---------|--------|
| **M21** | SSH harden | Harden script (key install + `PasswordAuth=off`) runs only if **`OperatorPubKey` non-empty** and `!SkipHarden`. Empty key → password auth can remain on after “full” deploy. Matches past Cudy incident class. | OPEN product/ops |
| **M22** | SSH harden timing | Password auth intentionally **not reloaded** until reboot so deploy SSH session survives. Between stage and reboot, password still works — by design. | BY DESIGN |
| **M23** | Deploy order | Agent (no harden) → network/guest → key re-assert → LuCI/PasswordAuth commit → storage/extroot → vpn_client or **defer after reboot**. Extroot path can return **PARTIAL** and require re-run for vpn_client. | BY DESIGN / UX friction |
| **M24** | Guest WiFi | `buildGuestWifiUCI` writes ssid/psk/hidden/isolate per radio; depends on template/intent `GuestEnable`. If guest.json says enabled but UCI never applied (plan skip / failed stage), guest appears “configured” in files only. | OPEN residual (verify apply path always commits UCI) |
| **M25** | vpn_client gate | Plan skips without USB/extroot — correct for 16MiB devices; travel router with USB must complete overlay before sing-box. | BY DESIGN |
| **M26** | Integrity | `UpdateFileHashes` narrow bootstrap only listed paths — avoids accepting full-host drift on first pin. | OK |

### Positive
- Plan/facts intersection with tests (vpn_client skip without USB)
- Key staged onto USB overlay before/after extroot copy
- Guest isolate=1 on AP sections

### Iteration log
| 6 | 2026-12-20 | edge provision, guest, SSH harden, integrity | 09b4540 |
| 7 | (next) | NVR/go2rtc exposure, git ship/build-host, policy/canary, notify/alerts dedupe | |

---

## Iteration 7 (partial) — NVR, notify (2026-12-20)

### Method
NVR API session checks; clip token redeem; notify AlertOnce cooldown.

### Findings

| ID | Area | Finding | Status |
|----|------|---------|--------|
| **M27** | `/api/nvr/clip` | Auth is **one-shot clip token** (no session). Issue requires session. Still requires **mTLS client cert** to reach mux — combined with H5, any fleet client cert + leaked clip URL can download. Path checked `PathUnderRoot`. | BY DESIGN soft / H5-adjacent |
| **M28** | NVR live/stream/ptz | `requireSession` present. | OK |
| **M29** | Notify | `AlertOnce` 15m cooldown; channel-specific shorter notes in comments; tests for batch dedupe. | OK |

### Iteration log
| 7 | 2026-12-20 (partial) | NVR clip token, notify cooldown | 09b4540 |
| 8 | (next) | git ship/build-host, policy/canary, secondary recovery port | |

---

## Iteration 8 — git ship/build-host, policy/canary, secondary recovery (2026-12-20)

### Method
Session checks on git/canary/policy APIs; `ArmRecovery` bind/TTL/token/TLS/CIDR; `CompleteShip` fromDir.

### Findings

| ID | Area | Finding | Status |
|----|------|---------|--------|
| **M30** | Git ship/projects | Routes checked sample all use `requireSession`. | OK |
| **M31** | Canary / policy | `requireSession` on mutations and reads. | OK |
| **M32** | Secondary recovery | Armed only (not always-on); default bind **0.0.0.0**; TTL max 2h; Bearer token; TLS required unless explicitly disabled; optional `ALLOW_CIDR`; per-IP fail lockout; UFW open only if `NETDUCTOR_RECOVERY_UFW=1`. | BY DESIGN (high-power when armed) |
| **M33** | CompleteShip `--from` | Any readable directory on primary for session holder — intentional operator path; no path jail beyond “is dir”. | BY DESIGN ops |
| **M34** | Build-host claim | Token→host binding (earlier iter) remains the right model. | OK |

### Positive
- Recovery does not listen until arm; auto-disarm on TTL
- Backup key not served on wire (`serveKey := false`)
- Ship job state machine gates CompleteShip

### Residual cross-links
- Git/canary still behind **H5**: any valid **client cert** without session cannot call these *if* requireSession is present — **they are OK**. Contrast aptguard/stack watchdog which lack session.

### Iteration log
| 8 | 2026-12-20 | git ship, canary/policy, secondary recovery | 90489c0 |
| 9 | (next) | migrate API, release download, registry, devices/onboard, smoke/jobs | |

---

## Iteration 9 — migrate, release, registry, jobs, smoke, onboard (2026-12-20)

### Method
Session checks on migrate/release/registry/jobs/smoke/devices/onboard; jobs type whitelist; ImportReleaseDir SHA rules; registry bind address.

### Findings

| ID | Area | Finding | Status |
|----|------|---------|--------|
| **M35** | migrate / release / registry / jobs / smoke / onboard / devices | Sampled handlers all use **`requireSession`**. | OK |
| **M36** | Jobs | Only registered types (`stack.apply`, `doctor.run`); unknown type rejected. | OK |
| **M37** | Release import | Requires **SHA256SUMS**; verifies hash for names prefixed `netductor*`. Other files in dir copied without hash — low risk under session. | OK residual |
| **M38** | Local registry | Docker publish **`127.0.0.1:5000`** by default — not WAN. Optional htpasswd. | OK |
| **M39** | Smoke API | Runs `netductor smoke <mode>` under session — host load / side effects possible; intentional ops probe. | BY DESIGN |
| **M40** | Migrate run | Full `migrate.RunAll` under session; skippable via env. | BY DESIGN |

### Positive
- Job type allowlist prevents arbitrary runners via API
- Release import refuses binaries without matching SUMS entry
- Registry loopback binding reduces accidental public exposure

### Iteration log
| 9 | 2026-12-20 | migrate, release, registry, jobs, smoke, onboard | dfd6f84 |
| 10 | (next) | DNS/blocky, svcpaths/failover, metrics/history, cleanup | |

---

## Iteration 10 — DNS/blocky, svcpaths/failover, metrics, cleanup (2026-12-20)

### Method
Session on dns/svc-paths/cleanup/metrics APIs; custom list URL validator + tests; cleanup dry-run; failover tick; metrics History limit.

### Findings

| ID | Area | Finding | Status |
|----|------|---------|--------|
| **M41** | DNS / svc-paths / cleanup / metrics APIs | Sampled routes use **`requireSession`**. | OK |
| **M42** | Custom blocklist URL | `https` only; rejects credentials, localhost, private/link-local IPs; tests cover bad cases. Mitigates SSRF into blocky fetch. | OK |
| **M43** | Custom URL → YAML | URL written as list item; no explicit ban on CR/LF in host/path (parser usually rejects). Residual injection if validation ever loosened. | OPEN residual low |
| **M44** | Cleanup API | GET = dry-run (`Run(false)`); POST needs `apply: true` to mutate. | OK |
| **M45** | Metrics history | Session required; `limit` defaults 180, no hard max — huge limit could stress memory on large history.jsonl. | OPEN low |
| **M46** | Svc-paths failover | API + timer; anti-flap thresholds in state; bootstrap health timer falls back if agent down. | OK residual |
| **M47** | Blocky reload | Prefers HTTP refresh on 127.0.0.1:4000; fallback restart. | OK |

### Positive
- DNS list catalog vs custom URL split with audit logs
- Failover lock/tick design documented in code comments
- Cleanup safe default on GET

### Iteration log
| 10 | 2026-12-20 | DNS/blocky, svcpaths, metrics, cleanup | b2baa4a |
| 11 | (next) | TG classic handlers (non-widget), CLI dry-run gaps, doctor/heal | |

---

## Iteration 11 — TG classic, CLI dry-run, doctor/heal (2026-12-20)

### Method
TG message/callback admin gates; classic edge revoke/delete callback payload; classic user revoke; `refuseIfDryRun` call sites; `WatchdogOnce` / heal.

### Findings

| ID | Area | Finding | Status |
|----|------|---------|--------|
| **M48** | TG classic callback | Gate is `admin != 0 && From.ID != admin`. If **admin unset (0)**, any From can drive callbacks. Messages require `Chat.ID == admin` (admin 0 ≈ no DMs accepted). Misconfig → open callbacks. | OPEN config/ops |
| **M49** | Classic user revoke | `handlers_cb_users` **revoke runs immediately** (no confirm step). Edge classic uses confirm + **id in callback** (`e:y_rev:<id>`) — better than widget H4. | OPEN UX |
| **M50** | Classic edge revoke/delete | Target embedded in callback data — not live focus. | OK (contrast H4) |
| **M51** | CLI `--dry-run` | `refuseIfDryRun` only on **edge** + **secondary** mutation CLIs. vpn/mtls/dns/install/aptguard/firewall/… ignore flag or use separate dry paths (e.g. vpn ApplyConfigDryRun). Inconsistent operator model. | OPEN product |
| **M52** | Stack CLI | `--dry-run` on apply prints and skips execute. | OK |
| **M53** | WatchdogOnce | Recovers incomplete apply first; try-restart core units; does not wipe healthy services. API `/api/stack/watchdog` still **H6**. | OK + H6 |
| **M54** | Doctor | Read-only checks; CollectDoctor for API/TG. | OK |

### Positive
- Classic edge confirm binds device id in button data
- Message handler ignores non-admin chats when admin configured
- Watchdog respects apply transaction recovery

### Iteration log
| 11 | 2026-12-20 | TG classic, CLI dry-run gaps, doctor/heal | 5c34e44 |
| 12 | (next) | Remaining internal packages sample (session, paths, statefile, httpx rate limit) | |

---

## Iteration 12 — session, paths, statefile, httpx (2026-12-20)

### Method
Read `session.Create/Valid/Revoke`, `statefile.SaveJSON`, `httpx.PlaneLimiter`, `paths` roots and secrets.

### Findings

| ID | Area | Finding | Status |
|----|------|---------|--------|
| **M55** | Session store | Token is **256-bit random**; only **SHA-256 hash** filename stored; max 72h; path traversal blocked on load. Create uses **`WriteFile`** (not temp+rename) — small race/window vs statefile atomic pattern. | OK residual |
| **M56** | Session IP | Meta stores client IP at issue; **`Valid` does not bind** subsequent requests to that IP. | BY DESIGN |
| **M57** | Loopback issue | `/api/session/issue` loopback-only (earlier) — primary defense for mint. | OK |
| **M58** | statefile | Atomic temp+sync+rename; 0600; parent 0700; distinguishes NotExist. | OK |
| **M59** | PlaneLimiter | Per-IP sliding window; consecutive denies → ban; **does not trust X-Forwarded-For** unless coded otherwise (uses RemoteAddr only). Applied on agent plane. | OK |
| **M60** | paths/secrets | `WriteSecret` 0600 non-atomic; secrets under EtcDir. Non-root StateDir → `~/.netductor`. | OK residual |
| **M61** | Session vs H5 | Strong session design does **not** protect routes that omit `requireSession` (see H5). | cross-link |

### Positive
- Hash-at-rest for operator tokens
- Rate limit anti-bypass (no proxy headers by default)
- Durable JSON writes for registry-like state

### Iteration log
| 12 | 2026-12-20 | session, paths, statefile, httpx | 7621cbe |
| 13 | (next) | Remaining TG widget residual + enroll edge-plane DMZ paths | |

---

## Iteration 13 — TG widget residual, edge enroll / plane DMZ (2026-12-20)

### Method
Re-read widget auth (`handleWidgetQuery`), `y_edge_rev`/`y_edge_del` vs `y_rv` ConfirmTarget, enroll auth + `RestrictAgentMTLSToIP`, edge-plane-public comments.

### Findings

| ID | Area | Finding | Status |
|----|------|---------|--------|
| **H1** (reconfirm) | Widget auth | `admin != 0 && From.ID != 0 && From.ID != admin` — **From.ID == 0 skips admin check**. Widgets default **off** (`NETDUCTOR_TG_WIDGETS=1`). Telegram may still reject sendWidget. | OPEN |
| **H4** (reconfirm) | `y_edge_rev` / `y_edge_del` | Confirm screen shows focus but **does not** `appSetConfirmTarget`. Execute path uses **live `focus`**, unlike `rv`→`y_rv` which binds ConfirmTarget. TOCTOU if focus changes between prompts. | OPEN |
| **M62** | Widget flags | Default off + security stderr warning + INPUT_MEDIA_WIDGET_NOT_ALLOWED fallback to classic. | OK residual |
| **M63** | Enroll | Needs **bootstrap or recovery** token + rate limit; no session (first contact). Concurrent reserve/abort on recovery codes. Device token not issued until approve/pickup. | OK design |
| **M64** | Enroll → UFW pin | `RestrictAgentMTLSToIP` after enroll — travel NAT path. **Does not** remove permanent `edge-plane-public` Anywhere if that mode is on; app-layer pending DMZ still relies on **RequireApproved** for agent APIs. | BY DESIGN + ops |
| **M65** | Pending status | `RequireApproved` rejects pending/revoked — pending cannot drive agent cmd plane with empty token. | OK |
| **M66** | Classic edge | Callback embeds device id (`e:y_rev:<id>`) — safer than widget H4. | OK contrast |

### Positive
- Enroll atomic reserve for recovery codes
- Token pickup model (no token on pending enroll)
- Widget off by default after TG RCE disclosures

### Iteration log
| 13 | 2026-12-20 | widget residual H1/H4, enroll DMZ | 0b42a4f |
| 14 | (next) | Summary rollup of open H/M across iters 1–13 | |

---

## Iteration 14 — Rollup open High/Medium (2026-12-20)

Consolidated from iters 1–13. **Code was not changed** during this audit series.

### High (fix or confirm)

| ID | Title | Where | Risk if abused | Suggested fix direction |
|----|-------|-------|----------------|-------------------------|
| **H5/H6** | Host-mutating API without session on shared mTLS mux | `api_aptguard.go` apply/scan; `api_stack.go` watchdog (+ peers with any client cert) | Compromised **edge/secondary client cert** can aptguard-apply or watchdog primary | `requireSession` or explicit **role/CN allowlist** (operator vs agent) on all host mutations; never “any client cert = ops” |
| **H1** | Widget `From.ID == 0` bypasses admin check | `widget_core.go` handleWidgetQuery | Forged/odd client payloads when widgets on | Reject `From.ID == 0` when admin set; same as classic strictness |
| **H2** | Shell in build_role extract/build | `cmd/netductor-agent/build_role.go` | Path/cmd injection if workDir/src ever attacker-influenced | `exec.Command` without `bash -lc`; argv only |
| **H4** | Widget edge revoke/delete TOCTOU | `widget_app.go` `y_edge_rev` / `y_edge_del` use live `focus` | Confirm for A, navigate to B, OK → acts on B | Mirror `y_rv`: `appSetConfirmTarget` on prompt; execute only bound target |

### Medium — real ops / product

| ID | Topic | Note |
|----|-------|------|
| **M10/M15** | Backup offsite ack under API flap | Agent retries lastDone; still noisy historically |
| **M20** | Stale edge agent version after enroll | No hard min-agent gate |
| **M21** | SSH harden needs OperatorPubKey | Empty key → password may remain |
| **M24** | Guest “enabled” in json without UCI | Skip/fail stage desync |
| **M48** | TG classic callback if admin=0 | Open callbacks |
| **M49** | Classic user revoke no confirm | Instant revoke |
| **M51** | CLI `--dry-run` incomplete | Only edge/secondary systematically |
| **M18** | uplink-AB ufw best-effort | Silent closed ports |

### Medium / Low — residual, by design, or cosmetic

| ID | Note |
|----|------|
| **M11** | stack/status, bot-status, health readable with any client cert — soft recon |
| **M43** | Custom DNS URL CR/LF residual |
| **M45** | Metrics history limit unbounded upper |
| **M55/M60** | Session/secret write non-atomic vs statefile |
| **M62–M66** | Widgets off; enroll DMZ; classic edge id-in-callback OK |
| **L1–L9** | Debt, dual health, cosmetic |

### Explicitly OK / BY DESIGN (do not treat as bugs)

- mTLS `RequireAndVerifyClientCert` + revoke check  
- Session hash-at-rest, loopback issue, jobs type allowlist  
- Registry `127.0.0.1:5000`, release import SHA for `netductor*`  
- Custom blocklist URL anti-SSRF  
- Cleanup GET = dry-run  
- Recovery HTTP only when armed + Bearer + TTL  
- Enroll bootstrap/recovery + pending without agent token  
- Classic edge confirm embeds device id  
- Channel RTT sustained thresholds  

### Priority recommendation (when leaving audit-only mode)

1. **H5/H6** — highest fleet impact  
2. **H4** + **H1** — TG destructive safety (widgets off mitigates somewhat)  
3. **H2** — build_role shell  
4. **M21/M24/M20** — edge deploy automation parity  
5. **M51** — dry-run consistency  
6. Ship release **> 0.9.796** for fleet Apply UI / secondary download already on main  

### Coverage map (this audit)

| Iter | Area |
|------|------|
| 1–3 | Architecture, H1/H2/H4 seed |
| 4 | API mux auth gap H5 |
| 5 | uplink-AB, channels |
| 6 | edge provision, guest, SSH, integrity |
| 7 | NVR, notify |
| 8 | git ship, canary, recovery |
| 9 | migrate, release, registry, jobs |
| 10 | DNS/blocky, svcpaths, metrics, cleanup |
| 11 | TG classic, CLI dry-run, doctor |
| 12 | session, paths, statefile, httpx |
| 13 | widget + enroll reconfirm |
| 14 | This rollup |

### Next (iter 15+)

Optional deeper passes: `internal/vpn` config gen vs sing-box 1.14 docs line-by-line; fleet prepare/commit race tests; secondary agent cmd handler exhaustiveness — only if product needs another audit wave. **Fix phase starts when operator asks to leave audit-only.**

---

## Iteration 15 — fleet races, secondary cmd parity, VPN 1.14 markers (2026-12-20)

### Method
`PrepareLocal` / `ReadyFresh` / `PrepareFleetStrict` / `CommitFromStage`; `runAgentCmd` vs `allowedSecondaryCmd`; client/secondary builders for `default_domain_resolver`, reject actions, DNS type+server.

### Findings

| ID | Area | Finding | Status |
|----|------|---------|--------|
| **M67** | Fleet prepare | `WriteReady` during download uses state **download/failed**, not **ready**. `ReadyFresh` requires `State==ready` && `SHA_OK` — commit cannot install mid-download. | OK |
| **M68** | Fleet strict barrier | Offline secondary aborts prepare before staging fleet-wide. | OK |
| **M69** | Commit already-at-version | If control already on tag, still queues egress upgrades; **zero online secondaries → error**. Sets `applyOK=true` while returning `fleetErr` so `FinishNodeApply(true)` can mark success despite egress failure. | OPEN product/logic |
| **M70** | Secondary allowlist | `allowedSecondaryCmd` mirrors `runAgentCmd` (reboot, upgrade, prepare:, install:singbox, restart allowlist, …). Unknown cmds rejected at queue. | OK |
| **M71** | VPN clientcfg | Tests assert no legacy inbound sniff / block outbound; reject via route **action**. `default_domain_resolver` set on client/secondary/primary paths (1.12+). | OK residual |
| **M72** | secondary_builders DNS | type+server style comments for 1.12/1.14; WG under endpoints for AB (iter 5). | OK residual |
| **M73** | WaitPrepareEgress | Filters by LastCmdAt vs QueuedAt (−2s skew); timeout 15m default. Residual: stuck pending if agent never reports. | residual |

### Positive
- Stage binaries size/hash checked before install  
- Secondary pin path avoids full `install singbox` (config rewrite)  
- Fleet prepare does not mark ready until both assets hashed  

### Cross-links
- Does **not** close H5 (API auth) or H4 (widget focus)  
- Release > 0.9.796 still needed for TG fleet UI simplification on deployed bots  

### Iteration log
| 15 | 2026-12-20 | fleet races, secondary cmd parity, VPN 1.14 markers | be8cc89 |
| 16 | (optional) | Stop or re-open only on operator request | |

---

## Fix batch 2026-12-20 (High + Medium)

Code changes (left audit-only mode):

| ID | Change |
|----|--------|
| **H5/H6** | `requireSession` on all aptguard routes + `/api/stack/watchdog` + `/api/stack/status` |
| **H1** | Widget: reject `From.ID==0` or non-admin when admin configured |
| **H4** | `edge_rev`/`edge_del` bind `ConfirmTarget`; execute uses bound target |
| **H2** | `build_role`: tar/go without `bash -lc` |
| **M69** | Commit already-at-version: `applyOK=false` on fleetErr |
| **M48** | Classic TG callbacks require admin≠0 and From.ID |
| **M49** | Classic user revoke → confirm `u:yrev:` |
| **M20** | `MinAgentVersion=0.9.700`; Extra `agent_below_min` on heartbeat |
| **M21** | Already fail-closed when pubkey missing before reboot/net (verified) |
| **M51** | vpn apply already has `--dry-run` path; broader CLI parity deferred |
| **M24/M10** | Deferred (needs deploy integration tests / already has retry) |

---

## Fix batch M24 guest (2026-12-20)

Agreed: soft PARTIAL (optional guest), default **visible** SSID.

| Change | Detail |
|--------|--------|
| **Default visible** | `GuestHideExplicit` — hide only if `guest_hidden` was set; empty → broadcast |
| **Soft deploy** | `applyGuestOnEdge` fail → warn PARTIAL, continue deploy, overlay `partial_fail` |
| **Rollback enabled** | agent `guest enable` / template: UCI fail → `enabled=false` in guest.json |
| **Reconcile** | agent boot: if enabled but `network.guest` missing → one re-apply |

Still open elsewhere: M51 dry-run breadth, M10/M15 backup ack noise.

