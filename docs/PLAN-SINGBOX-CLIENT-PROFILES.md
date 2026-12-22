# Plan: sing-box client profiles (SR parity + RU-exit A/B)

Status: **done** (code) — steps 1–6 + dedicated `uplink-ab` profile; release deferred until fleet soak  
Related: `docs/CLIENT-PROFILES.md`, `internal/vpn/sr_profiles.go`, `internal/vpn/clientcfg.go`, `internal/vpn/route_builders.go` (`ru-exit` / `exit-in`)

## Goal

Reproduce Shadowrocket-style modes for the **official sing-box client** (SFM/SFI):

- **Separate remote JSON** per mode (not one mega-selector for all policies).
- **Operator (allowlist / you):** several profiles.
- **Everyone else:** only profile **1** (full via secondary).
- Ads lists maintained on the server; generator always rebuilds JSON and **links** lists (does not hand-edit user files).

## Profiles

| ID | Who | Client behaviour | Server behaviour |
|----|-----|------------------|------------------|
| **1 `via-s-full`** | **Default for all users** | All traffic → `secondary`. No client RU→direct. | On **S:** RU → direct (egress IP); rest → uplink → P. Ads: **blocky on path**. |
| **2 `via-s-local-ru`** | Operator | RU/banks/geo → `direct` (phone ISP). Rest → `secondary`. Client-side ad reject. | S: non-RU → uplink → P; ads on S for proxy path. |
| **3 `via-p-full`** | Operator | All traffic → `core`. | Exit from **P** (`direct`). No S split. |
| **4a `via-p-split-server`** | Operator | All traffic → `core`. | On **P:** RU → `ru-exit` → S:4443 `exit-in` → RU IP; **non-RU → `direct` on P**. |
| **4b `via-p-split-client`** | Operator | **Non-RU → `direct` on phone.** RU → `core`. | On **P:** traffic that arrives can go `ru-exit` (often only RU reaches P). |

### 4a vs 4b (both ship)

- **4a:** abroad, “normal internet from VPS IP, Russian services from RU IP”. Split is on **primary**.
- **4b:** abroad, “local phone internet, only RU sites through our chain”. Split is on **client**.

## Primary (`ru-exit`) work — is it large?

**No. Small, targeted change.**

Already present:

- S: `exit-in` :4443 → `direct`
- P: outbound `ru-exit` → S:4443 when exit target + `secondary_exit_uuid` exist

Today when exit is on, code sets **`finalOut = "ru-exit"`** (everything from P goes to S).  

Needed for **4a**:

1. Keep outbound `ru-exit`.
2. Add route rules: RU domain/keyword/geoip → `ru-exit`.
3. Set **`finalOut = "direct"`** (non-RU stays on P).
4. Tests for “RU rule present, final is direct, ru-exit outbound exists”.
5. `vpn apply` / existing exit enable path unchanged except routing shape.

Optional later: feature flag if someone still wants “all via ru-exit”.

**4b** needs little/no extra P logic if client only sends RU to `core` and P can keep final `ru-exit` for that path — or same RU rules as 4a for consistency.

## Client JSON generation

- Extend generator (today `SingBoxClientJSON`) with **`profile` parameter** (or `SingBoxClientJSONProfile(e, profileID)`).
- One function writes full JSON; profiles differ by outbounds + route/dns + whether client ads rule-set is attached.
- HTTP/TG: one **remote profile URL per id** (same pattern as current client JSON download).
- Operator: list/picker like SR Config. Others: only `via-s-full`.

SFM: multiple **Remote** profiles; switch = select profile on Dashboard (official client behaviour).

## Ads lists (simple ownership)

**Who writes the full client config?** Only the **generator**.

**Who updates blocklists?** A small **list updater** on control:

1. Downloads source domain lists (reuse sources aligned with `ShadowrocketGeneralBlockFor` / same family of lists).
2. Writes artifact under e.g. `/var/lib/netductor/client-rules/` (domains file and/or `.srs`).
3. Does **not** patch user JSON by hand.

Then generator runs (on demand, on apply, or after list refresh) and produces JSON that **references** those rule-sets (local path served over HTTPS, or remote rule-set URL). Client remote profile refresh pulls new JSON; rule-sets refresh with the core.

So: generator upgrade does not “wipe hand-edited ads”; lists live beside the generator and are re-linked every build.

## Implementation order

1. **P route:** RU → `ru-exit`, final `direct` (4a foundation) + tests. ✅
2. **Generator profiles 1–3** (no dependency on P change for 1–2; 3 is core-only). ✅ (+ 4a/4b generator paths)
3. **Generator profiles 4a / 4b** + TG/API URLs for operator. ✅
4. **Default everyone → profile 1**; lock others to operator allowlist. ✅
5. **Ads list updater** + wire into profiles that need client-side block (especially 2; optional on others). ✅
6. Docs: `CLIENT-PROFILES.md` + short TG help; mark SR still supported in parallel until parity verified. ✅

**Also:** AB testing moved to dedicated remote profile `uplink-ab` (only `ab-*` outbounds); daily profiles no longer inject AB.

**0.9.810+:** daily remote JSON has **no** `selector`/`proxy` group — single egress per profile; missing endpoints fail closed.

## Out of scope (this plan)

- Renaming VLESS tags for cosmetics only.
- Removing Shadowrocket Config (keep until sing-box profiles proven).
- Mesh / multi-control changes.

## Acceptance

- Non-operator: only full-via-S JSON; RU IP from S when using Russian sites; foreign IP via uplink path.
- Operator: can install remote profiles 1, 2, 3, 4a, 4b (+ `uplink-ab` when enabled) and switch in SFM.
- 4a: foreign site → primary IP; RU site → secondary IP (with exit enabled). Note: `ru-exit` on P is global for all core users when enabled; client JSON for 3 and 4a is identical.
- 4b: foreign site → phone ISP; RU site → secondary IP via P→S.
- List updater refreshes ads without manual JSON edits; regenerate still attaches lists.


## Deferred (product, 2026-12-22)

Not blockers for current generator; track until explicit decision.

### D1 — UI: two names, one server path (`via-p-full` vs `via-p-split-server`)

- **Client:** keep **two** profile labels in catalog/TG so the operator can tell “full via core” vs “core + RU split on P” by name.
- **Server JSON:** both IDs already emit the **same** client config (all → `core`). Optional later: single generator path + HTTP alias/symlink so `/sing-box/via-p-full.json` and `via-p-split-server.json` share one build (no behavioral change).
- **Server data plane:** there is **no** per-profile switch. When exit is **on**, **all** core traffic gets RU → `ru-exit` (4a behaviour). When exit is **off**, all core traffic is primary IP (closer to “full”). The phone cannot signal “I am profile 3 vs 4a” with today’s UUID/inbound model.
- **Do not** reintroduce selector groups on daily profiles to fake the difference.

### D2 — Primary `geoip-ru.srs` provisioning

- Secondary already `fetchGeoIPRU` at install → `/var/lib/netductor/geoip-ru.srs`.
- Primary **uses** that path when present (0.9.812) but does **not** auto-fetch yet.
- **Next small step:** same optional fetch on primary (stack apply / vpn apply / host baseline), fail-soft skip on error — not remote rule-set dial at sing-box start.
- Secondary cannot “share” its file over the network for primary’s local rule-set without copying or a safe fetch on P.

### D3 — Equal node baseline (mesh) — see fleet plan

Desire: every server node has the same baseline artifacts (geoip, dns bits, vpn helpers) so any node can play egress/control roles more evenly. Track under [PLAN-FLEET-MESH-EVOLUTION.md](PLAN-FLEET-MESH-EVOLUTION.md) Phase 1/2 host baseline — not only client profiles.
