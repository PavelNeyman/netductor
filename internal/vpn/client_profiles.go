package vpn

import (
	"fmt"
	"strings"
)

// Client sing-box remote profile IDs (PLAN-SINGBOX-CLIENT-PROFILES).
const (
	ClientProfileViaSFull     = "via-s-full"         // 1: all via secondary; RU split on S
	ClientProfileViaSLocalRU  = "via-s-local-ru"     // 2: RU direct on phone; rest via S
	ClientProfileViaPFull     = "via-p-full"         // 3: all via core/primary
	ClientProfileViaPSplitSrv = "via-p-split-server" // 4a: all via core; RU exit on P
	ClientProfileViaPSplitCli = "via-p-split-client" // 4b: non-RU direct on phone; RU via core
	ClientProfileUplinkAB     = "uplink-ab"          // operator AB lab: only ab-* outbounds
)

// ClientProfileMeta is UI-facing metadata for remote JSON profiles.
type ClientProfileMeta struct {
	ID       string
	LabelEN  string
	LabelRU  string
	HelpEN   string
	HelpRU   string
	Operator bool // false → available to all users
}

// ClientProfiles returns ordered profile catalog.
func ClientProfiles() []ClientProfileMeta {
	return []ClientProfileMeta{
		{
			ID: ClientProfileViaSFull, LabelEN: "Via Secondary · full", LabelRU: "Через Secondary · всё",
			HelpEN:   "All traffic via secondary. RU sites exit S IP; rest uplink→P.",
			HelpRU:   "Весь трафик через secondary. RU — IP S; остальное uplink→P.",
			Operator: false,
		},
		{
			ID: ClientProfileViaSLocalRU, LabelEN: "Via Secondary · local RU", LabelRU: "Через Secondary · RU с телефона",
			HelpEN:   "RU/banks/geo on phone ISP; rest via secondary; client ads reject.",
			HelpRU:   "RU/банки/geo с ISP телефона; остальное через secondary; ads reject на клиенте.",
			Operator: true,
		},
		{
			ID: ClientProfileViaPFull, LabelEN: "Via Primary · full", LabelRU: "Через Primary · всё",
			HelpEN:   "All traffic via primary (core). No secondary hop.",
			HelpRU:   "Весь трафик через primary (core). Без secondary.",
			Operator: true,
		},
		{
			ID: ClientProfileViaPSplitSrv, LabelEN: "Via Primary · RU exit on server", LabelRU: "Через Primary · RU-exit на сервере",
			HelpEN:   "All via core; on P only RU goes ru-exit→S, non-RU from primary IP.",
			HelpRU:   "Всё через core; на P только RU → ru-exit→S, остальное IP primary.",
			Operator: true,
		},
		{
			ID: ClientProfileViaPSplitCli, LabelEN: "Via Primary · local non-RU", LabelRU: "Через Primary · не-RU с телефона",
			HelpEN:   "Non-RU on phone ISP; RU via core (P may send to S exit).",
			HelpRU:   "Не-RU с ISP телефона; RU через core (P может отдать в S exit).",
			Operator: true,
		},
		{
			ID: ClientProfileUplinkAB, LabelEN: "Uplink AB · lab only", LabelRU: "Uplink AB · только тесты",
			HelpEN:   "Only experimental AB paths (nomux/wg/ws/…); switch inside this profile. Not for daily use.",
			HelpRU:   "Только экспериментальные AB-пути; переключение внутри профиля. Не для повседневного использования.",
			Operator: true,
		},
	}
}

// NormalizeClientProfile maps aliases to canonical IDs. Empty → via-s-full (default for all).
func NormalizeClientProfile(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "", "1", "full-s", "via-s", "via-s-full", "secondary", "s-full":
		return ClientProfileViaSFull
	case "2", "local-ru", "via-s-local-ru", "s-local-ru", "wl":
		return ClientProfileViaSLocalRU
	case "3", "via-p", "via-p-full", "core", "primary":
		return ClientProfileViaPFull
	case "4a", "via-p-split-server", "p-split-server", "split-server":
		return ClientProfileViaPSplitSrv
	case "4b", "via-p-split-client", "p-split-client", "split-client":
		return ClientProfileViaPSplitCli
	case "ab", "uplink-ab", "ab-lab", "uplink_ab":
		return ClientProfileUplinkAB
	default:
		return ClientProfileViaSFull
	}
}

// ClientProfileAllowed is the coarse gate (operator = full multi-profile, not AB-lab-only).
// Prefer ClientProfileAllowedForUser when the account name is known.
func ClientProfileAllowed(profileID string, operator bool) bool {
	id := NormalizeClientProfile(profileID)
	if id == ClientProfileViaSFull {
		return true
	}
	if id == ClientProfileUplinkAB {
		return operator // full operator; AB-lab-only uses ClientProfileAllowedForUser
	}
	return operator
}

// ClientProfileAllowedForUser: via-s-full for everyone; uplink-ab for full operator or AB allowlist;
// other operator profiles only for full operator (fleet account / SubBoth) — not AB-lab-only.
func ClientProfileAllowedForUser(name, profileID string) bool {
	id := NormalizeClientProfile(profileID)
	if id == ClientProfileViaSFull {
		return true
	}
	if id == ClientProfileUplinkAB {
		// Lab profile only when AB is on; fleet operator or explicit allowlist.
		if !LoadUplinkABConfig().Enabled {
			return false
		}
		return IsFullClientProfileOperator(name) || UplinkABUserAllowed(name)
	}
	return IsFullClientProfileOperator(name)
}

// SingBoxClientJSONProfile builds remote client JSON for a named profile.
func SingBoxClientJSONProfile(e ClientEndpoints, profileID string) ([]byte, error) {
	id := NormalizeClientProfile(profileID)
	switch id {
	case ClientProfileViaSFull:
		return singBoxClientJSONFor(e, clientJSONOpts{
			wantSecondary: true, wantCore: false, wantCoreViaS: false,
			ruDirectOnClient: false, finalPrefer: "secondary",
		})
	case ClientProfileViaSLocalRU:
		// Only secondary + direct; RU/geo on phone; no core / no selector groups.
		return singBoxClientJSONFor(e, clientJSONOpts{
			wantSecondary: true, wantCore: false, wantCoreViaS: false,
			ruDirectOnClient: true, clientAdsReject: true, finalPrefer: "secondary",
		})
	case ClientProfileViaPFull:
		return singBoxClientJSONFor(e, clientJSONOpts{
			wantSecondary: false, wantCore: true, wantCoreViaS: false,
			ruDirectOnClient: false, finalPrefer: "core",
		})
	case ClientProfileViaPSplitSrv:
		// All traffic to core; RU split is on primary (ru-exit).
		return singBoxClientJSONFor(e, clientJSONOpts{
			wantSecondary: false, wantCore: true, wantCoreViaS: false,
			ruDirectOnClient: false, finalPrefer: "core",
		})
	case ClientProfileViaPSplitCli:
		// Non-RU on phone ISP; RU via core only — no multi-outbound groups.
		return singBoxClientJSONFor(e, clientJSONOpts{
			wantSecondary: false, wantCore: true, wantCoreViaS: false,
			ruViaCore: true, finalPrefer: "direct",
		})
	case ClientProfileUplinkAB:
		return singBoxClientJSONFor(e, clientJSONOpts{
			wantABOnly: true, ruDirectOnClient: false, finalPrefer: "",
		})
	default:
		return nil, fmt.Errorf("unknown client profile %q", profileID)
	}
}

type clientJSONOpts struct {
	wantSecondary    bool
	wantCore         bool
	wantCoreViaS     bool // legacy dual-hop; unused by current profiles
	wantABOnly       bool // uplink AB lab: only ab-* outbounds (+ selector)
	ruDirectOnClient bool // profile 2: RU/geo → direct, rest → egress
	ruViaCore        bool // profile 4b: RU/geo → core, final = direct (non-RU local)
	clientAdsReject  bool // attach ads rule-set → reject
	finalPrefer      string // secondary | core | direct — single egress, no selector
}
