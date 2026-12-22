**EN** · [RU](ru/CLIENT-PROFILES.md)

See docs/ru/CLIENT-PROFILES.md



## sing-box remote profiles (0.9.804+)

Official SFI/SFM / pure sing-box use **separate remote JSON** per mode (not one mega-selector for all policies).

| ID | Audience | Client behaviour |
|--|--|--|
| `via-s-full` | **Default for everyone** | All traffic → secondary. RU split on S (not on phone). |
| `via-s-local-ru` | Operator | RU/banks/geo → direct on phone; rest → secondary; client ads reject. |
| `via-p-split-server` | Operator | All → core. On **P** when **exit on**: RU → `ru-exit`→S; non-RU primary IP. (`via-p-full` = legacy URL alias, same JSON, hidden from catalog.) |
| `via-p-split-client` | Operator | Non-RU → direct on phone; RU → core. |
| `uplink-ab` | Operator (lab) | **Only** experimental AB outbounds (`ab-nomux`, `ab-wg`, …). Switch inside this profile. Not mixed into daily configs. |

**URLs** (token from `netductor vpn sub-token <user>` / TG Access):

- Default: `https://<vpn-host>/sub/<token>/sing-box.json` → `via-s-full`
- Named: `https://<vpn-host>/sub/<token>/sing-box/<profile-id>.json`
- Query: `?profile=via-p-full`

Non-operators receive only `via-s-full` (403 on other profile IDs).

**CLI:** `netductor vpn client-profiles` · `netductor vpn client-ads update|status`

**Ads lists:** `netductor vpn client-ads update` writes `/var/lib/netductor/client-rules/` (`ads-domains.txt`, `ads-source.json`). Generator links them for `via-s-local-ru`; public serve: `GET /client-rules/ads-source.json`.

**Uplink AB:** enable on control as before; use remote profile `uplink-ab` only. Daily profiles never inject `ab-*` tags. Classic VLESS `/sub/<token>` list also does **not** include AB URIs (AB is JSON-only).

### Generator contract (0.9.810+)

| Profile | Client outbounds | `route.final` | Selector groups |
|--|--|--|--|
| `via-s-full` | `secondary`, `direct` | `secondary` | none |
| `via-s-local-ru` | `secondary`, `direct` (+ RU→direct, ads) | `secondary` | none |
| `via-p-split-server` (alias `via-p-full`) | `core`, `direct` | `core` | none |
| `via-p-split-client` | `core`, `direct` (RU→core) | `direct` | none |
| `uplink-ab` | `ab-*` only | `proxy` selector | AB paths only |

Missing secondary/core endpoints → JSON generation **errors** (no silent all-direct config).

IDs `via-p-full` / `3` / `4a` normalize to **`via-p-split-server`**. RU path on P = **`exit_enabled` only**.

**Option C:** one **Via Primary** remote profile + fleet-wide **RU exit** toggle (TG Nodes / Web / `netductor secondary exit`). No second UUID, no per-user exit.

**Primary `ru-exit` is global** (when exit target is configured): any traffic that arrives on core and matches RU domain/keyword rules goes `ru-exit`→S. There is no per-client-profile switch on P. Practical effect:

- exit **off** → both profiles = pure primary IP;
- exit **on** → both behave like 4a for RU domains (foreign still primary IP).

Primary exit rules: **domain_suffix / domain_keyword**, plus **`geoip-ru` → ru-exit** when `/var/lib/netductor/geoip-ru.srs` exists (same local file as secondary; no remote download at start).

**Remote JSON dials one secondary** (`loadOnlineSecondary`: preferred/active first). Classic VLESS `/sub/<token>` may list several online peers; SFM profile JSON stays single-egress by design.

**SR Config** remains supported in parallel until sing-box parity is verified on device.

## Service access policy

Per-user internal service ACL (Lampac, git, …) is described in [PLAN-SERVICE-ACCESS-POLICY.md](PLAN-SERVICE-ACCESS-POLICY.md). Operators set checkboxes in TG/Web; enforcement is sing-box `auth_user` routes. Optional **service-net** VIPs (`10.88.0.0/24`, `netductor servicenet apply`) DNAT to loopback listeners on primary.

## SR Config profiles (0.9.209+)

| ID | Audience | Notes |
|--|--|--|
| `operator-mobile` | Operator phone/Mac on LTE or foreign Wi‑Fi | RU/banks DIRECT, home `10.9.8.0/24` DIRECT, work CIDRs DIRECT, ads REJECT, service-net + shop PROXY, FINAL PROXY |
| `operator-fullproxy` | Operator on foreign Wi‑Fi “all via VLESS” | No client RU DIRECT (secondary split), work+home DIRECT, service-net PROXY, FINAL PROXY |
| `family` | Family phones | RU/banks DIRECT, ads REJECT, FINAL PROXY; no work/shop/service-net |

**CLI:** `netductor vpn sr-config list` · `netductor vpn sr-config family` · `-o /path.conf`

**Work CIDRs:** `/etc/netductor/work-direct-cidrs` or `NETDUCTOR_WORK_DIRECT_CIDRS` (one CIDR per line).

**TG:** Users → Access → **SR Config** (operator: picker; others: Family).

**Apple TV:** no SR Config — VLESS only; DNS/ads/split on secondary.

**Scene / On Demand:** configure on device (SSID → disconnect at home router-VPN; cellular → Connect + operator-mobile).
