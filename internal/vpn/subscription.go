package vpn

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/PavelNeyman/netductor/internal/region"
)

// Sub profiles control what the subscription URL serves (client auto-refresh).
const (
	SubSecondary = "secondary" // default for normal users — RU entry only
	SubPrimary   = "primary"   // abroad core only (vacation RU-exit via primary→… depends on routing)
	SubBoth      = "both"      // operator / explicit dual list
)

func NormalizeSubProfile(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case SubPrimary, "core":
		return SubPrimary
	case SubBoth, "all", "dual":
		return SubBoth
	default:
		return SubSecondary
	}
}

// EffectiveSubProfile: empty → secondary; operator defaults to both if unset historically dual.
func EffectiveSubProfile(u *UserRecord) string {
	if u == nil {
		return SubSecondary
	}
	if p := NormalizeSubProfile(u.SubProfile); u.SubProfile != "" {
		return p
	}
	if strings.EqualFold(u.Name, "operator") {
		return SubBoth
	}
	return SubSecondary
}

// SetSubProfile stores profile and refreshes subscription files (links UUID unchanged).
func SetSubProfile(name, profile string) error {
	r, err := loadRegistry()
	if err != nil {
		return err
	}
	u := findUser(r, name)
	if u == nil {
		return fmt.Errorf("user not found")
	}
	u.SubProfile = NormalizeSubProfile(profile)
	if err := writeRegistry(r); err != nil {
		return err
	}
	return WriteSubscriptionFiles(name)
}

// secondaryProfileLabel is a URI-fragment label: region (+ flag) when set, else IP-based legacy.
func secondaryProfileLabel(reg, publicIP string, index int) string {
	return region.ProfileFragment(reg, publicIP, index)
}

func uniqueProfileLabel(base string, used map[string]int) string {
	n := used[base]
	used[base] = n + 1
	if n == 0 {
		return base
	}
	return fmt.Sprintf("%s-%d", base, n+1)
}

// SubscriptionBody returns the complete VLESS profile list.
// secondary: the active promoted service-plane peer, core only if none.
// primary: core. both: active promoted peer plus core.
func SubscriptionBody(name string) (string, error) {
	r, err := loadRegistry()
	if err != nil {
		return "", err
	}
	u := findUser(r, name)
	if u == nil {
		return "", fmt.Errorf("user not found")
	}
	if !u.Enabled {
		return "", fmt.Errorf("user disabled")
	}
	nl := string([]byte{10})
	core := strings.TrimSpace(VLESSLink(name, u.UUID))
	var secondaries []string
	seen := make(map[string]bool)
	usedLabels := make(map[string]int)
	var abRelayIP, abPBK, abSID, abSNI string
	for i, sec := range loadOnlineSecondarys() {
		label := uniqueProfileLabel(secondaryProfileLabel(sec.Region, sec.PublicIP, i), usedLabels)
		link := strings.TrimSpace(ClientLinkForSecondaryProfile(
			name, u.UUID, sec.Host, sec.PBK, sec.SID, sec.SNI,
			label,
		))
		if link == "" || seen[link] {
			continue
		}
		seen[link] = true
		secondaries = append(secondaries, link)
		if abRelayIP == "" {
			abRelayIP, abPBK, abSID, abSNI = sec.Host, sec.PBK, sec.SID, sec.SNI
		}
	}
	// Operator uplink A/B profiles (extra ports on secondary → exp S→P underlays)
	if abRelayIP != "" {
		for _, link := range UplinkABSubscriptionLinks(name, u.UUID, abRelayIP, abPBK, abSID, abSNI) {
			link = strings.TrimSpace(link)
			if link == "" || seen[link] {
				continue
			}
			seen[link] = true
			secondaries = append(secondaries, link)
		}
	}
	var parts []string
	switch EffectiveSubProfile(u) {
	case SubPrimary:
		if core != "" {
			parts = append(parts, core)
		}
	case SubBoth:
		parts = append(parts, secondaries...)
		if core != "" && !seen[core] {
			parts = append(parts, core)
		}
	default:
		parts = append(parts, secondaries...)
		if len(parts) == 0 && core != "" {
			parts = append(parts, core)
		}
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("no subscription profiles available")
	}
	return strings.Join(parts, nl) + nl, nil
}

func SubscriptionBase64(name string) (string, error) {
	body, err := SubscriptionBody(name)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString([]byte(body)), nil
}

func WriteSubscriptionFiles(name string) error {
	body, err := SubscriptionBody(name)
	if err != nil {
		return err
	}
	dir := filepath.Join(Clients(), name)
	_ = os.MkdirAll(dir, 0o700)
	nl := string([]byte{10})
	_ = os.WriteFile(filepath.Join(dir, "subscription.txt"), []byte(body), 0o600)
	b64 := base64.StdEncoding.EncodeToString([]byte(body))
	_ = os.WriteFile(filepath.Join(dir, "subscription.b64"), []byte(b64+nl), 0o600)
	return nil
}

// SubscriptionSingBoxJSON returns a full client config (TUN + VLESS Reality) for official SFI/SFM / pure sing-box.
// Prefer remote profile URL over base64 vless list when the client expects JSON.
// Default remote JSON is via-s-full (RU split on secondary).
func SubscriptionSingBoxJSON(name string) ([]byte, error) {
	return SubscriptionSingBoxJSONProfile(name, ClientProfileViaSFull)
}

// SubscriptionSingBoxJSONProfile builds client JSON for a named remote profile.
// Non-operator users may only receive via-s-full (and legacy local-ru for default URL).
func SubscriptionSingBoxJSONProfile(name, profileID string) ([]byte, error) {
	r, err := loadRegistry()
	if err != nil {
		return nil, err
	}
	u := findUser(r, name)
	if u == nil {
		return nil, fmt.Errorf("user not found")
	}
	if !u.Enabled {
		return nil, fmt.Errorf("user disabled")
	}
	id := NormalizeClientProfile(profileID)
	if !ClientProfileAllowedForUser(name, id) {
		return nil, fmt.Errorf("profile %s not allowed for this user", id)
	}
	e := ResolveClientEndpoints(name, u.UUID)
	return SingBoxClientJSONProfile(e, id)
}

// IsFleetOperatorAccount matches TG work-profile / multi-profile operators by name.
// "operator", "pavel" (install default), NETDUCTOR_WORK_PROFILE_USER, or NETDUCTOR_FULL_PROFILE_USERS (comma list).
func IsFleetOperatorAccount(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return false
	}
	if n == "operator" || n == "pavel" {
		return true
	}
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("NETDUCTOR_WORK_PROFILE_USER"))); v != "" && n == v {
		return true
	}
	if v := strings.TrimSpace(os.Getenv("NETDUCTOR_FULL_PROFILE_USERS")); v != "" {
		for _, p := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(p), name) {
				return true
			}
		}
	}
	return false
}

// IsFullClientProfileOperator: all remote profiles (1–4b + AB).
// Fleet operator account, or SubBoth (explicit dual subscription).
func IsFullClientProfileOperator(name string) bool {
	if IsFleetOperatorAccount(name) {
		return true
	}
	return SubProfileOf(name) == SubBoth
}

// IsClientProfileOperatorUser: show multi-profile UI (full operator or AB-lab account).
func IsClientProfileOperatorUser(name string) bool {
	return IsFullClientProfileOperator(name) || UplinkABUserAllowed(name)
}

// SubProfileOf returns effective subscription list profile for UI.

func SubProfileOf(name string) string {
	r, err := loadRegistry()
	if err != nil {
		return SubSecondary
	}
	return EffectiveSubProfile(findUser(r, name))
}

// CycleSubProfile secondary → primary → both → secondary.
func CycleSubProfile(name string) (string, error) {
	cur := SubProfileOf(name)
	next := SubSecondary
	switch cur {
	case SubSecondary:
		next = SubPrimary
	case SubPrimary:
		next = SubBoth
	default:
		next = SubSecondary
	}
	if err := SetSubProfile(name, next); err != nil {
		return "", err
	}
	return next, nil
}
