# Plan: CLI `--dry-run` parity (M51) + related tech debt

**Status:** deferred (product)  
**Date:** 2026-12-21  
**Refs:** living review M51; residual backlog after fleet/session/guest fixes

## Goal

Operator model: any mutating CLI accepts global `--dry-run` / `-n` and either:

- prints the planned effect and exits 0 without side effects, or  
- refuses with a clear `dry-run: <cmd> not executed` (current `refuseIfDryRun` pattern).

## Already covered

| Area | Behavior |
|------|----------|
| `stack apply --dry-run` | Preflight + mode; no install |
| `vpn apply --dry-run` | `ApplyConfigDryRun` |
| edge mutations | `refuseIfDryRun` |
| secondary mutations | `refuseIfDryRun` |
| host-audit, some firewall, git migrate | partial dry paths |

## Gaps to close (when implementing)

Sweep `cmd/netductor/cli_*.go` for mutations that ignore `o.DryRun`:

1. `install` (singbox-bin, lampac, …) — at least refuse or print pin target  
2. `mtls` / cert issue-rotate  
3. `dns` / blocky apply  
4. `aptguard apply`  
5. `backup restore` / destructive backup ops  
6. any remaining `netductor …` one-shots not wired through `parseCLIOpts`

**Acceptance:** `go test` + manual matrix: each mutation with `--dry-run` does not change disk/services; without flag still works.

## Out of scope / intentional

### Control-only apply (`--control-only` / legacy `ApplyOpts`)

Not a dry-run gap. Default `stack apply` is **fleet** (prepare→commit→egress).  
`--control-only` is emergency primary-only. Alerts/logs already say control-only.  
Do not merge paths; document in operator runbooks only.

### Backup offsite TG noise (M10/M15 class)

**Code (2026-12-21):** pre-apply `backup_pull` timeout no longer sends 🔴 TG; stderr + fail mark only; post-apply `RetryBackupOffsite` remains the TG gate.  
Further polish (single summary alert, longer wait) optional later.

### Client sing-box JSON deprecations

Generator uses 1.14 shape (`http_clients` / `http_client`, route sniff actions, no `download_detour` / `independent_cache`).  
Devices must **re-fetch** JSON after release to drop client warnings.

## Implementation order (later)

1. Inventory CLI mutations without DryRun  
2. Prefer `refuseIfDryRun` for destructive; real dry for high-traffic (vpn/stack already)  
3. One table in `docs/CLI.md` or help text: which commands support dry-run  
