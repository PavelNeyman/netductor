# Plan: unified fleet upgrade (prepare → install) + pins + integrity

**Status:** design only — no implementation in this document’s landing commit  
**Date:** 2026-12-17  
**Scope:** control (primary) + egress (secondary) host agents; edge routers out of v1  
**Related tip work (already in main, may be unreleased):** integrity `accept` / `accept-paths`, narrow sing-box hash after pin, TG control/egress labels, `sb_ver` on cards (`986e0dd` and parents)

---

## 1. Goals

1. **One operator action** (“update fleet” / one TG flow) brings **all target host nodes** (control + every selected egress) to the same ND release **and** declared component pins (sing-box, …).
2. Upgrade is **two-phase**: **prepare** (download + verify everywhere) → **install** (replace + restart in order). Install does not start until prepare has succeeded on all targets (strict default).
3. No more happy-path dependency on: manual `secondary cmd upgrade:vX` after every `stack apply`, separate TG 📦 pin as the only way to move sing-box, or `stack apply` only to refresh integrity hashes.
4. Keep an escape hatch: control-only apply, skip pins, abort before install if any node fails prepare.

Non-goals (v1): OpenWrt/edge agent train in the same barrier; lampac/docker; full 2PC with cross-node rollback of a committed peer.

---

## 2. Background (why we are here)

| Topic | Current state | Pain |
|--------|----------------|------|
| Secondary upgrade | Since **0.9.148**: no auto fan-out / no `desired_release` self-update; stack apply prints manual `upgrade:vX` | Operator always updates P+S together in TG → extra step |
| Spontaneous upgrades | Removed after version SoT / heal chaos (0.9.146–148) | Must not bring back silent self-update |
| sing-box pin | Separate TG 📦 / `install:singbox`; binary-only; pin **1.14.9** in code | Two lifecycles: ND vs VPN runtime |
| Integrity | Full manifest on stack apply; tip can narrow-update sing-box hash after pin | Drift alerts after intentional pin; `stack apply` same-version used as hash refresh is awkward |
| Availability | Preflight “secondaries online” exists; does not download-ahead | “P committed, S never got the tarball” |

---

## 3. Target model

### 3.1 Phases

```text
┌───────────── PREPARE ─────────────┐     ┌──────────── INSTALL ────────────┐
│ preflight (sums, floor, backup…)  │     │ re-check ready freshness         │
│ require targets online (strict)   │     │ 1) control: ND pair (+ pins)     │
│ stage binaries on control         │────▶│ 2) each egress: agent upgrade    │
│ cmd prepare:vX → each egress      │     │    then pin plane if needed      │
│ wait Ready / Failed / timeout     │     │ health + integrity per step      │
│ barrier: all Ready or abort       │     │ fleet version skew alert if any  │
└───────────────────────────────────┘     └──────────────────────────────────┘
```

### 3.2 Per-node prepare contract

On **control** and each **egress**:

- Download release assets required for that role into a **stage** directory (not the live path).
- Verify **SHA256SUMS** (same trust model as today).
- Persist `ready.json`: `{tag, role, paths[], sha_ok, ts}`.
- **Do not** replace `/usr/local/bin/netductor*` or restart units in prepare.

Agent command sketch: `prepare:v0.9.796` (or structured job id).  
Idempotent: already staged same tag+sha → Ready immediately.

### 3.3 Install order (strict default)

1. **Control** — commit ND pair from stage (existing stack atomicity / rollback where applicable).  
2. **Egress agents** — `upgrade:vX` consuming local stage (or pull if stage missing only as fallback — prefer stage-only in strict mode).  
3. **Pin plane** (per node, after that node’s ND binary is live): for each pin in release meta with live≠pin → fetch if not staged → `check` → restart → `UpdateFileHashes(path)`.

Order rationale: egress upgrade talks to control API; control should be on the new release first.

### 3.4 Pins inside the train

Release declares pins (already partially in code: `SingBoxPinnedVersion` + SHA map).

| Component | On prepare | On install |
|-----------|------------|------------|
| sing-box | Optional stage tarball on each node that runs it | Diff live vs pin; install binary-only; check; restart; narrow integrity |
| Others later | Same pattern when pin map exists | |

Flags:

- `--skip-pins` — ND only  
- Pins never use silent full `WriteManifest` unless end-of-train explicit full snapshot policy

### 3.5 Integrity policy

| Event | Integrity action |
|-------|------------------|
| Successful component install (sing-box, …) | `UpdateFileHashes([that path])` only |
| Successful full fleet install (optional) | `WriteManifest()` once on control (and on S for local manifest) |
| Manual drift accept | `netductor integrity accept` / `accept-paths` (tip) |
| Do **not** require same-version `stack apply` only to clear sing-box hash | Superseded by pin step + UpdateFileHashes |

### 3.6 Availability and strictness

**Prepare preflight (strict default):**

- Every **target** egress: online (heartbeat window as today).  
- Zero targets offline → fail prepare (no partial download orchestration).  

**Before install:**

- Each target `ready.json` for **same tag**, not older than TTL (e.g. 2h).  
- Soft re-check heartbeat; if offline after Ready → fail install start (retry prepare).  

**Policies:**

| Policy | Behavior |
|--------|----------|
| `strict` (default for “update all”) | All targets Ready required |
| `control-only` | No egress in barrier; today’s primary-only apply |
| `best-effort` | Install control + Ready egress; alert skipped offline (explicit opt-in only) |

Do **not** restore `desired_release` background self-update on secondary.

### 3.7 Operator UX

**CLI**

```text
netductor stack prepare vX.Y.Z [--targets all|id,…]
netductor stack commit  vX.Y.Z [--skip-pins]
netductor stack apply   vX.Y.Z   # = prepare + commit under strict policy (one shot)
```

**TG**

- One entry: **Update fleet** / versions hub “all nodes”.  
- UI shows two steps: Prepare (progress per node) → Install (progress per node).  
- Confirm once; do not require separate mental model of “apply P then cmd S then 📦”.  
- Repair still available: single-node upgrade, 📦 force pin, control-only.

**Alerts**

- Prepare failed / timeout per node  
- Install failed per node + version skew  
- Pin check failed + rollback of that binary  

---

## 4. Implementation phases

### Phase A — Contract & state (no behavior change to default apply yet)

**Partial (2026-12-18):** `stack prepare` / `prepare-status`, `ready.json` under `stage/<tag>/`, agent `prepare:vX`, strict online before queue. Commit/install still Phase B.

1. Document ready.json schema + stage paths (`/var/lib/netductor/stage/<tag>/`).  
2. Agent: accept `prepare:vX`, download node+agent assets, verify sums, write ready.  
3. Primary: stage local assets the same way.  
4. CLI: `stack prepare` status listing Ready/Failed.  
5. Tests: idempotent prepare; bad SHA → Failed.

### Phase B — Commit from stage

**Partial (2026-12-18):** `stack commit`, `stack apply-fleet`; secondary `upgrade:vX` prefers fleet stage; control-only flag. Pins still Phase D.

1. Control install reads stage when present (same atomic pair rules as current apply).  
2. Egress `upgrade:vX` prefers stage; clears ready on success.  
3. `stack commit` orchestrates P then S; waits agent CmdDone.  
4. Flag `stack apply` = prepare+commit; `control-only` preserves 0.9.148 primary-only path.

### Phase C — Auto barrier (product default)

1. Default TG “all nodes” and CLI apply without `--control-only` use strict prepare barrier.  
2. Remove operator burden of manual secondary cmd for the happy path (hint becomes “use apply” not “run cmd”).  
3. Doctor: report skew control vs egress versions.

### Phase D — Pins in train

**Partial (2026-12-18):** after control commit / primary-only apply — `InstallSingBoxBinaryOnly` + check/restart + narrow integrity; after egress `upgrade:vX` — same via `install singbox-bin`. `--skip-pins` escape. No separate apply-fleet CLI (only `stack apply`).

1. Release pin list consumed by prepare (stage sing-box tarball) and commit (diff install).  
2. Reuse binary-only + check + prev rollback from current pin path.  
3. TG 📦 remains force/repair, not primary path.  
4. Wire `UpdateFileHashes` after pin step (already sketched in tip).

### Phase E — Polish

**Partial (2026-12-18):** stage prune 48h; wait secondary upgrade after commit; TG fleet confirm text; doctor independent_cache/legacy sniff; S clears stage after upgrade.

1. TTL/expiry of ready; disk cleanup of old stages.  
2. Progress events to TG (percent / node state).  
3. Optional best-effort policy for multi-S later.  
4. Changelog + runbook: dual-phase, strict, skip-pins, control-only.

---

## 5. Explicitly out of scope / later

- Edge/OpenWrt in the same prepare barrier (different arch/channel).  
- Reintroducing heartbeat `desired_release` auto-pull.  
- Cross-node rollback of a successful peer after another peer fails install (alert + manual).  
- Merging lampac/image updates into pin plane until they have the same SHA story.

---

## 6. Acceptance criteria

1. One TG (or CLI) fleet update: all selected host nodes end on tag vX with matching agent/node versions under strict connectivity.  
2. If any target offline at prepare → **no** live binary change on any node.  
3. If prepare incomplete → **no** install phase.  
4. sing-box pin moves with the train when live≠pin (unless `--skip-pins`); integrity hash for sing-box updates without a dummy same-version stack apply.  
5. Control-only path still works for canary.  
6. No spontaneous secondary upgrade without an operator-started prepare/commit/apply.

---

## 7. Already done on tip (do not re-litigate)

- Client selector + localhost clash_api independent of server env  
- Pin 1.14.9 + remote install journal  
- `integrity status|accept|accept-paths`; narrow hash helper  
- TG displayRole control/egress; egress sb_ok/sb_ver display path  
- Primary/secondary pin success markers `result=ok`  

These ship with the next ND release; this plan builds **on** them for fleet orchestration.

See **§8** for a full pin/review backlog matrix (TIP vs PLAN vs OUT).

---


## 8. Pin + review backlog (from chat) — map onto this concept

Items below came from the **sing-box pin / integrity / TG / review** thread. Each is either already on **main tip** (unreleased), absorbed by prepare→install, or still open.

### 8.1 Status legend

| Tag | Meaning |
|-----|---------|
| **TIP** | Code on main (`97c9f04` / `986e0dd` …), not necessarily on host until next ND release |
| **PLAN** | Not coded; belongs in phases A–E above |
| **DONE-HOST** | Already executed on prod (e.g. pin 1.14.9 live) but automation still incomplete |
| **OUT** | Explicitly not part of this train |

### 8.2 Pin / sing-box

| Item | Status | How it fits prepare→install |
|------|--------|------------------------------|
| Server pin **1.14.9** + SHA map in code | TIP + **DONE-HOST** (P and S upgraded via TG 📦) | Release meta remains source of truth; **Phase D** stages tarball in prepare and installs on diff |
| Binary-only install (no config rewrite on pin) | TIP / existing | Keep on commit pin-step; config migration stays in generators at ND build time |
| TG 📦 + confirm + `install:singbox` journal | TIP | Becomes **repair/force**; happy path = fleet prepare→install pin plane |
| Primary/secondary pin order (P then S) | DONE-HOST manual | Same order inside **install**: control ND → egress ND → pins per node (or pin immediately after that node’s ND binary) |
| `result=ok` / `result=fail` for MarkDone (review M2) | TIP | Keep for repair path; fleet commit uses job state Ready/Failed instead of log scraping |
| Residual sing-box **config** deprecations on server (route `default_domain_resolver`, etc.) | **PLAN** (verify) | Not a pin-binary issue. Before/with Phase D: audit generated server JSON against 1.14 migration docs; fix generators so `check` is clean after pin-in-train |
| Client JSON 1.13/1.14 migration (legacy sniff, independent_cache, selector, clash_api localhost) | TIP | Out of host train; stays in subscription/export path |
| Jump to 1.14 without canary | Rejected as default | Train still allows `--skip-pins` / control-only for ND-first canary |

### 8.3 Integrity (review M1 + operator pain)

| Item | Status | How it fits |
|------|--------|-------------|
| Full manifest only via `stack apply` same-version | Pain | **Superseded**: no longer the happy path to clear sing-box drift |
| Narrow hash after pin (`UpdateFileHashes`) | TIP | **Default** after every successful pin step in commit |
| `integrity accept` / `accept-paths` CLI | TIP | Manual escape; accept-paths used by automation; full accept for deliberate baseline |
| Pin must not baseline unrelated drifts (M1) | TIP | Codified: pin → only `/usr/local/bin/sing-box`; full snapshot optional end-of-train |
| Auto-heal ignores sing-box (by design) | Keep | Avoids masking VPN binary changes; train updates hash explicitly |

### 8.4 TG / roles / egress status (review L1–L5)

| Item | Status | How it fits |
|------|--------|-------------|
| displayRole **control / egress** | TIP | Labels only; on-disk role file may stay primary\|secondary dual-write until separate ADR |
| Widget LAB Primary/Sec → Control/Egress | TIP | Same |
| Egress card sing-box active + **version** (`sb_ver`) | TIP | Needs next ND on control + agent heartbeat field on S; train does not replace this UX |
| Control card sing-box version in services table | TIP | Same |
| Nodes list version for `role=control` | TIP | Same |
| Machine-readable `sb_ok=` / `sb_ver=` device line | TIP | Prefer this over brittle `sb= true` forever |
| On-disk `/etc/netductor/role` still primary\|secondary | **PLAN** (optional later) | Not required for upgrade train; dual-read remains |

### 8.5 Fleet upgrade policy (discussion → this plan)

| Item | Status | Phase |
|------|--------|-------|
| Auto-queue secondary after primary apply | **DONE** | commit queues + waits upgrade |
| Strict online check before changing binaries | **DONE** | prepare/commit strict |
| Prepare download everywhere, then install | **DONE** | prepare → commit |
| One TG button, two visible steps | **DONE** | Apply both → ScheduleApply; confirm text |
| `--skip-pins` / control-only canary | **DONE** | flags on apply/commit |
| Pins version-diff inside apply | **DONE** | pin plane after ND |
| Reintroduce heartbeat `desired_release` self-update | **OUT** | Forbidden |

### 8.6 Review items explicitly not blocking this train

| Item | Note |
|------|------|
| HTML/JS Telegram widgets | Still off / restricted upstream; not upgrade-path |
| Subscription URL brute-force beyond token+rate limit | Separate security backlog |
| Uplink-AB / channel incidents | Separate networking backlog |
| Edge enroll / UFW edge-plane | Separate edge backlog |
| F2 crash-safe Apply journal (older debt) | Overlaps stack recovery; coordinate with Phase B atomicity, do not block ready.json design |

### 8.7 Definition of done (pin ∩ train)

Fleet prepare→install for tag vX is done when:

1. Strict prepare: all targets Ready (ND assets + optional pin tarballs staged, SHA ok).  
2. Install: control then egress on vX; each node’s sing-box live matches pin **or** `--skip-pins`.  
3. Integrity: sing-box hash updated on each node that changed the binary; no reliance on dummy same-version apply.  
4. TG repair 📦 still works offline from the train.  
5. Control-only path unchanged for emergency.

---

## 9. Suggested implementation order
## 9. Suggested implementation order

**A → B → C → D → E**.  
Do not enable default strict multi-node apply until A+B are tested on the real P+S pair.  
Pins (D) can trail first ND-only dual-phase if needed, but product goal includes pins in the same train.
