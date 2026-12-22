package vpn

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/PavelNeyman/netductor/internal/paths"
	"github.com/PavelNeyman/netductor/internal/region"
)

// ClientEndpoints holds resolved core + preferred relay for a user.
type ClientEndpoints struct {
	Name          string
	UUID          string
	CoreHost      string
	CorePort      int
	CoreSNI       string
	CorePBK       string
	CoreSID       string
	SecondaryHost string
	SecondaryPort int
	SecondarySNI  string
	SecondaryPBK  string
	SecondarySID  string
}

type relayDevFile struct {
	Devices []struct {
		Name      string    `json:"name"`
		Region    string    `json:"region"`
		PublicIP  string    `json:"public_ip"`
		PBK       string    `json:"pbk"`
		SID       string    `json:"sid"`
		SNI       string    `json:"sni"`
		SingBoxOK bool      `json:"singbox_ok"`
		UplinkOK  bool      `json:"uplink_ok"`
		LastSeen  time.Time `json:"last_seen"`
	} `json:"devices"`
}

// OnlineSecondary is one live egress candidate for client links / subscription.
type OnlineSecondary struct {
	Host     string
	PBK      string
	SID      string
	SNI      string
	PublicIP string
	Region   string
	UplinkOK bool
}

func preferredSecondaryIP() string {
	for _, rel := range []string{
		filepath.Join(paths.EtcDir(), "preferred_secondary_ip"),
		filepath.Join(paths.EtcDir(), "secrets", "preferred_secondary_ip"),
	} {
		if b, err := os.ReadFile(rel); err == nil {
			if s := strings.TrimSpace(string(b)); s != "" {
				return s
			}
		}
	}
	return ""
}

// SetPreferredSecondaryIP writes operator preference for /sub profile order (empty clears).
func SetPreferredSecondaryIP(ip string) error {
	ip = strings.TrimSpace(ip)
	path := filepath.Join(paths.EtcDir(), "preferred_secondary_ip")
	if ip == "" {
		_ = os.Remove(path)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(ip+"\n"), 0o600)
}

// activeServicePlanePeers returns public IPs that may appear in /sub and the
// active peer's public IP (for stable VPN hostname advertising).
// Registry present: active_id (if still active) plus prepared/ready peers, so a
// new Secondary can be tested from the subscription before promotion.
// removed/failed never leak. Missing registry preserves legacy heartbeat-only behavior.
func activeServicePlanePeers() (allowed map[string]bool, activeIP string, present bool) {
	path := filepath.Join(paths.EtcDir(), "svc-paths", "peers.json")
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, "", false
	}
	allowed = make(map[string]bool)
	if err != nil {
		return allowed, "", true
	}
	var index struct {
		ActiveID string `json:"active_id"`
		Peers    []struct {
			ID       string `json:"id"`
			PublicIP string `json:"public_ip"`
			State    string `json:"state"`
		} `json:"peers"`
	}
	if json.Unmarshal(b, &index) != nil {
		return allowed, "", true
	}
	activeID := strings.TrimSpace(index.ActiveID)
	for _, peer := range index.Peers {
		ip := strings.TrimSpace(peer.PublicIP)
		if ip == "" {
			continue
		}
		state := strings.ToLower(strings.TrimSpace(peer.State))
		switch state {
		case "prepared", "ready":
			allowed[ip] = true
		case "active":
			if peer.ID == activeID {
				allowed[ip] = true
				activeIP = ip
			}
		}
	}
	return allowed, activeIP, true
}

func regionFromName(name string) string {
	return region.FromHostname(name)
}

func loadOnlineSecondarys() []OnlineSecondary {
	b, err := os.ReadFile(paths.SecondaryDevicesFile())
	if err != nil {
		return nil
	}
	var f relayDevFile
	if json.Unmarshal(b, &f) != nil {
		return nil
	}
	now := time.Now().UTC()
	activePeers, activeIP, hasPeerRegistry := activeServicePlanePeers()
	var out []OnlineSecondary
	for _, d := range f.Devices {
		d.PublicIP = strings.TrimSpace(d.PublicIP)
		// Heartbeat proves liveness. Registry, when present, allows the active
		// peer plus prepared/ready peers (migration profiles). removed/failed stay out.
		if hasPeerRegistry && !activePeers[d.PublicIP] {
			continue
		}
		d.PBK = strings.TrimSpace(d.PBK)
		d.SID = strings.TrimSpace(d.SID)
		d.SNI = strings.TrimSpace(d.SNI)
		if d.PublicIP == "" || d.PBK == "" || d.SID == "" {
			continue
		}
		if d.LastSeen.IsZero() || now.Sub(d.LastSeen) > 3*time.Minute {
			continue
		}
		// Phase 2: user /sub needs a live Reality listener. Heartbeat alone is not enough
		// (agent can be up while sing-box is down). UplinkOK is service-plane S→P and is
		// not required for pure client→egress internet, so it only demotes sort order.
		// Missing/false singbox_ok excludes the peer (zero value after unmarshal). After
		// primary upgrade, wait one agent heartbeat (~30s) if /sub looks empty.
		if !d.SingBoxOK {
			continue
		}
		sniName := d.SNI
		if sniName == "" {
			sniName = DefaultRealitySNI
		}
		// Stable VPN hostname only for the *active* peer (DNS still points at it).
		// prepared/ready candidates keep public_ip so the client reaches the new
		// node before promote / DNS cutover — otherwise both profiles hit A.
		host := d.PublicIP
		if h := vpnAdvertiseHost(); h != "" {
			if !hasPeerRegistry || activeIP == "" || d.PublicIP == activeIP {
				host = h
			}
		}
		reg := strings.TrimSpace(d.Region)
		if reg == "" {
			// Display-only hints from device name / hostname-shaped name (no write).
			if r := regionFromName(d.Name); r != "" {
				reg = r
			}
		}
		out = append(out, OnlineSecondary{host, d.PBK, d.SID, sniName, d.PublicIP, reg, d.UplinkOK})
	}
	// Preferred public IP first, then uplink-healthy, then the rest (stable order within buckets).
	pref := preferredSecondaryIP()
	if len(out) > 1 {
		var head, mid, tail []OnlineSecondary
		for _, r := range out {
			switch {
			case pref != "" && r.PublicIP == pref:
				head = append(head, r)
			case r.UplinkOK:
				mid = append(mid, r)
			default:
				tail = append(tail, r)
			}
		}
		out = append(head, append(mid, tail...)...)
	}
	return out
}

// EgressPreviewRow is a redacted /sub order view for migration cutover.
type EgressPreviewRow struct {
	Order     int    `json:"order"`
	PublicIP  string `json:"public_ip"`
	Host      string `json:"host"` // may be VPN hostname for active only
	Region    string `json:"region,omitempty"`
	UplinkOK  bool   `json:"uplink_ok"`
	PBKLen    int    `json:"pbk_len"`
	SIDLen    int    `json:"sid_len"`
	SNI       string `json:"sni"`
	Preferred bool   `json:"preferred"`
}

// EgressParityIssue is a registry peer that will not appear in /sub yet.
type EgressParityIssue struct {
	PeerID   string `json:"peer_id,omitempty"`
	PublicIP string `json:"public_ip"`
	State    string `json:"state"`
	Reason   string `json:"reason"`
}

// MigrationEgressPreview returns ordered /sub candidates (no secret material) and
// peers that are registered but missing from subscription (heartbeat/Reality/sing-box).
func MigrationEgressPreview() (rows []EgressPreviewRow, issues []EgressParityIssue, preferred string) {
	preferred = preferredSecondaryIP()
	online := loadOnlineSecondarys()
	seenIP := make(map[string]bool)
	for i, s := range online {
		rows = append(rows, EgressPreviewRow{
			Order:     i + 1,
			PublicIP:  s.PublicIP,
			Host:      s.Host,
			Region:    s.Region,
			UplinkOK:  s.UplinkOK,
			PBKLen:    len(s.PBK),
			SIDLen:    len(s.SID),
			SNI:       s.SNI,
			Preferred: preferred != "" && s.PublicIP == preferred,
		})
		seenIP[s.PublicIP] = true
	}
	// Compare to peers.json + devices.json for parity gaps.
	path := filepath.Join(paths.EtcDir(), "svc-paths", "peers.json")
	b, err := os.ReadFile(path)
	if err != nil {
		return rows, issues, preferred
	}
	var index struct {
		ActiveID string `json:"active_id"`
		Peers    []struct {
			ID       string `json:"id"`
			PublicIP string `json:"public_ip"`
			State    string `json:"state"`
		} `json:"peers"`
	}
	if json.Unmarshal(b, &index) != nil {
		return rows, issues, preferred
	}
	devPath := paths.SecondaryDevicesFile()
	db, _ := os.ReadFile(devPath)
	var f relayDevFile
	_ = json.Unmarshal(db, &f)
	now := time.Now().UTC()
	for _, peer := range index.Peers {
		st := strings.ToLower(strings.TrimSpace(peer.State))
		if st != "active" && st != "ready" && st != "prepared" {
			continue
		}
		ip := strings.TrimSpace(peer.PublicIP)
		if ip == "" {
			issues = append(issues, EgressParityIssue{PeerID: peer.ID, State: st, Reason: "empty public_ip"})
			continue
		}
		if seenIP[ip] {
			continue
		}
		reason := "not in /sub candidates"
		found := false
		for _, dd := range f.Devices {
			if strings.TrimSpace(dd.PublicIP) != ip {
				continue
			}
			found = true
			switch {
			case strings.TrimSpace(dd.PBK) == "" || strings.TrimSpace(dd.SID) == "":
				reason = "missing Reality pbk/sid (profile not ready)"
			case !dd.SingBoxOK:
				reason = "singbox_ok=false"
			case dd.LastSeen.IsZero() || now.Sub(dd.LastSeen) > 3*time.Minute:
				reason = "agent heartbeat stale (>3m)"
			default:
				reason = "filtered from /sub (check peer state vs active_id)"
			}
			break
		}
		if !found {
			reason = "no agent heartbeat for this IP"
		}
		issues = append(issues, EgressParityIssue{PeerID: peer.ID, PublicIP: ip, State: st, Reason: reason})
	}
	return rows, issues, preferred
}

func loadOnlineSecondary() (host, pbk, sid, sniName string) {
	rels := loadOnlineSecondarys()
	if len(rels) == 0 {
		return
	}
	return rels[0].Host, rels[0].PBK, rels[0].SID, rels[0].SNI
}

func ResolveClientEndpoints(name, uuid string) ClientEndpoints {
	e := ClientEndpoints{
		Name: name, UUID: uuid,
		CoreHost: publicIP(), CorePort: vlessPort(),
		CoreSNI: sni(), CorePBK: secret("singbox_reality_public"), CoreSID: secret("singbox_short_id"),
		SecondaryPort: 443,
	}
	e.SecondaryHost, e.SecondaryPBK, e.SecondarySID, e.SecondarySNI = loadOnlineSecondary()
	return e
}

// clientDialHost is the host clients dial for secondary/AB VLESS.
// Prefer topology host (active → advertise DNS, prepared → public IP); fallback env/file.
func clientDialHost(secondaryOrRelay string) string {
	h := strings.TrimSpace(secondaryOrRelay)
	if h != "" {
		return h
	}
	if h := strings.TrimSpace(os.Getenv("NETDUCTOR_VPN_HOST")); h != "" {
		return h
	}
	if b, err := os.ReadFile(filepath.Join(paths.EtcDir(), "vpn_hostname")); err == nil {
		if h := strings.TrimSpace(string(b)); h != "" {
			return h
		}
	}
	return ""
}

func ClientLinkForSecondaryLocal(name, uuid, relayIP, pbk, sid, sniName string) string {
	return ClientLinkForSecondaryProfile(name, uuid, relayIP, pbk, sid, sniName, "nd-secondary")
}

// ClientLinkForSecondaryProfile creates a VLESS URI for one Secondary.
// The profile label distinguishes entries that share DNS but use different Reality keys.
func ClientLinkForSecondaryProfile(name, uuid, relayIP, pbk, sid, sniName, profileLabel string) string {
	// Host from loadOnlineSecondarys / caller; do not re-prefer global DNS over explicit IP.
	host := clientDialHost(relayIP)
	if sniName == "" {
		sniName = DefaultRealitySNI
	}
	profileLabel = strings.TrimSpace(profileLabel)
	if profileLabel == "" {
		profileLabel = "nd-secondary"
	}
	profileLabel = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '-' || r == '_' || r == ' ' {
			return r
		}
		// Unicode regional-indicator symbols (flag emoji halves)
		if r >= 0x1F1E6 && r <= 0x1F1FF {
			return r
		}
		return '-'
	}, profileLabel)
	profileLabel = strings.Trim(profileLabel, "- ")
	if profileLabel == "" {
		profileLabel = "nd-secondary"
	}
	return fmt.Sprintf(
		"vless://%s@%s:443?encryption=none&flow=xtls-rprx-vision&security=reality&sni=%s&fp=%s&pbk=%s&sid=%s&type=tcp#%s",
		uuid, host, sniName, DefaultUTLSFingerprint, pbk, sid, profileLabel,
	)
}

func vlessOutbound(tag, host string, port int, uuid, sniName, pbk, sid string, detour string) map[string]any {
	o := map[string]any{
		"type": "vless", "tag": tag,
		"server": host, "server_port": port,
		"uuid": uuid, "flow": "xtls-rprx-vision",
		"tls": map[string]any{
			"enabled": true, "server_name": sniName,
			"utls":    map[string]any{"enabled": true, "fingerprint": DefaultUTLSFingerprint},
			"reality": map[string]any{"enabled": true, "public_key": pbk, "short_id": sid},
		},
	}
	if detour != "" {
		o["detour"] = detour
	}
	return o
}

// SingBoxClientJSON builds the legacy WL-oriented client (profile via-s-local-ru).
// Prefer SingBoxClientJSONProfile for explicit modes (PLAN-SINGBOX-CLIENT-PROFILES).
func SingBoxClientJSON(e ClientEndpoints) ([]byte, error) {
	// Default matches remote /sub/.../sing-box.json (via-s-full).
	return SingBoxClientJSONProfile(e, ClientProfileViaSFull)
}

// singBoxClientJSONFor is the shared generator for client remote profiles.
func singBoxClientJSONFor(e ClientEndpoints, opt clientJSONOpts) ([]byte, error) {
	if e.UUID == "" {
		return nil, fmt.Errorf("uuid required")
	}
	if e.CoreSNI == "" {
		e.CoreSNI = DefaultRealitySNI
	}
	if e.SecondarySNI == "" {
		e.SecondarySNI = DefaultRealitySNI
	}
	outbounds := []any{
		map[string]any{"type": "direct", "tag": "direct"},
	}
	hasRelay := e.SecondaryHost != "" && e.SecondaryPBK != ""
	hasCore := e.CoreHost != "" && e.CorePBK != ""

	secPort := e.SecondaryPort
	if secPort <= 0 {
		secPort = 443
	}
	corePort := e.CorePort
	if corePort <= 0 {
		corePort = 443
	}
	secHost := clientDialHost(e.SecondaryHost)
	coreHost := strings.TrimSpace(e.CoreHost)
	var mainChoices []string
	var abChoices []string
	var preferred string

	if opt.wantSecondary && hasRelay {
		if secHost == "" {
			secHost = strings.TrimSpace(e.SecondaryHost)
		}
		outbounds = append(outbounds, vlessOutbound("secondary", secHost, secPort, e.UUID, e.SecondarySNI, e.SecondaryPBK, e.SecondarySID, ""))
		mainChoices = append(mainChoices, "secondary")
		if preferred == "" {
			preferred = "secondary"
		}
	}
	if opt.wantCoreViaS && hasCore && hasRelay {
		outbounds = append(outbounds, vlessOutbound("core-via-secondary", coreHost, corePort, e.UUID, e.CoreSNI, e.CorePBK, e.CoreSID, "secondary"))
		mainChoices = append(mainChoices, "core-via-secondary")
	}
	if opt.wantCore && hasCore {
		outbounds = append(outbounds, vlessOutbound("core", coreHost, corePort, e.UUID, e.CoreSNI, e.CorePBK, e.CoreSID, ""))
		mainChoices = append(mainChoices, "core")
		if preferred == "" || opt.finalPrefer == "core" {
			preferred = "core"
		}
	}
	if preferred == "" && len(mainChoices) > 0 {
		preferred = mainChoices[0]
	}
	if opt.finalPrefer == "secondary" && containsStr(mainChoices, "secondary") {
		preferred = "secondary"
	}
	if opt.finalPrefer == "core" && containsStr(mainChoices, "core") {
		preferred = "core"
	}

	// Uplink A/B lives only in the dedicated uplink-ab profile (not mixed into daily configs).
	if opt.wantABOnly {
		if !hasRelay {
			return nil, fmt.Errorf("uplink-ab requires secondary endpoints")
		}
		// Same gate as ClientProfileAllowedForUser for uplink-ab: fleet operator OR AB allowlist.
		if e.Name == "" || !(IsFullClientProfileOperator(e.Name) || UplinkABUserAllowed(e.Name)) {
			return nil, fmt.Errorf("uplink-ab not enabled for this user")
		}
		cfgAB := LoadUplinkABConfig()
		if !cfgAB.Enabled {
			return nil, fmt.Errorf("uplink AB disabled on control plane")
		}
		sniAB := e.SecondarySNI
		if sniAB == "" {
			sniAB = DefaultRealitySNI
		}
		abHost := clientDialHost(e.SecondaryHost)
		if abHost == "" {
			abHost = strings.TrimSpace(e.SecondaryHost)
		}
		for _, p := range ResolveUplinkABProfiles(cfgAB) {
			if p.Port <= 0 || abHost == "" {
				continue
			}
			tag := "ab-" + p.ID
			outbounds = append(outbounds, vlessOutbound(tag, abHost, p.Port, e.UUID, sniAB, e.SecondaryPBK, e.SecondarySID, ""))
			abChoices = append(abChoices, tag)
		}
		for _, p := range ResolveUplinkABReverseProfiles(cfgAB) {
			if p.Port <= 0 || abHost == "" {
				continue
			}
			tag := "ab-rev-" + p.ID
			outbounds = append(outbounds, vlessOutbound(tag, abHost, p.Port, e.UUID, sniAB, e.SecondaryPBK, e.SecondarySID, ""))
			abChoices = append(abChoices, tag)
		}
		if len(abChoices) == 0 {
			return nil, fmt.Errorf("uplink-ab: no AB profiles resolved (enable paths / material)")
		}
		preferred = abChoices[0]
	}

	// Daily profiles: one purpose-built egress, no selector "groups".
	// AB lab only: selector among ab-* paths (that is the point of the lab profile).
	if !opt.wantABOnly {
		if opt.wantSecondary && !containsStr(mainChoices, "secondary") {
			return nil, fmt.Errorf("secondary endpoints required for this client profile")
		}
		if opt.wantCore && !containsStr(mainChoices, "core") {
			return nil, fmt.Errorf("core endpoints required for this client profile")
		}
	}
	final := "direct"
	if opt.wantABOnly {
		if len(abChoices) == 0 {
			return nil, fmt.Errorf("uplink-ab: no AB outbounds")
		}
		sel := append([]string{}, abChoices...)
		sel = append(sel, "direct")
		if preferred == "" {
			preferred = abChoices[0]
		}
		outbounds = append(outbounds, map[string]any{
			"type": "selector", "tag": "proxy",
			"outbounds": sel,
			"default":   preferred,
		})
		final = "proxy"
	} else {
		switch opt.finalPrefer {
		case "secondary":
			final = "secondary"
		case "core":
			final = "core"
		case "direct":
			final = "direct"
		default:
			if preferred != "" {
				final = preferred
			} else if len(mainChoices) > 0 {
				final = mainChoices[0]
			}
		}
		if final == "" {
			return nil, fmt.Errorf("client profile has no egress outbound")
		}
		// finalPrefer secondary/core must match built outbounds (checked above).
		if (final == "secondary" || final == "core") && !containsStr(mainChoices, final) {
			return nil, fmt.Errorf("client profile egress %q missing from outbounds", final)
		}
	}

	dnsRules := []any{}
	if opt.ruDirectOnClient || opt.ruViaCore {
		dnsRules = []any{
			map[string]any{"domain_suffix": RuDirectSuffixes(), "server": "ya"},
			map[string]any{"domain_keyword": RuDirectKeywords(), "server": "ya"},
		}
	}

	routeRules := []any{
		map[string]any{"action": "sniff"},
		map[string]any{"protocol": "dns", "action": "hijack-dns"},
		map[string]any{"ip_is_private": true, "outbound": "direct"},
		map[string]any{"network": "udp", "port": 443, "action": "reject"},
		map[string]any{"ip_version": 6, "action": "reject"},
	}
	if opt.ruDirectOnClient {
		// Profile 2: RU/banks/geo stay on phone ISP; rest uses final (secondary).
		routeRules = append(routeRules,
			map[string]any{"domain_suffix": RuDirectSuffixes(), "outbound": "direct"},
			map[string]any{"domain_keyword": RuDirectKeywords(), "outbound": "direct"},
			map[string]any{"rule_set": []string{"geoip-ru"}, "outbound": "direct"},
		)
	}
	if opt.ruViaCore {
		// Profile 4b: only RU through core; non-RU stays final=direct (phone ISP).
		if !containsStr(mainChoices, "core") {
			return nil, fmt.Errorf("via-p-split-client requires core endpoints")
		}
		routeRules = append(routeRules,
			map[string]any{"domain_suffix": RuDirectSuffixes(), "outbound": "core"},
			map[string]any{"domain_keyword": RuDirectKeywords(), "outbound": "core"},
			map[string]any{"rule_set": []string{"geoip-ru"}, "outbound": "core"},
		)
	}
	if opt.clientAdsReject {
		routeRules = append(routeRules, clientAdsRejectRouteRules()...)
	}

	cfg := map[string]any{
		"log": map[string]any{"level": "warn"},
		"dns": map[string]any{
			"servers": []any{
				map[string]any{"type": "udp", "tag": "ya", "server": "77.88.8.8"},
				map[string]any{"type": "udp", "tag": "quad9", "server": "9.9.9.9", "detour": final},
				map[string]any{"type": "udp", "tag": "google", "server": "8.8.8.8", "detour": final},
			},
			"rules":    dnsRules,
			"final":    "quad9",
			"strategy": "ipv4_only",
		},
		"inbounds": []any{
			map[string]any{
				"type": "tun", "tag": "tun-in",
				"address":      []string{"172.19.0.1/30"},
				"auto_route":   true,
				"strict_route": true,
			},
		},
		"outbounds": outbounds,
		"route": map[string]any{
			"rule_set": []any{
				map[string]any{
					"tag":         "geoip-ru",
					"type":        "remote",
					"format":      "binary",
					"url":         "https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-ru.srs",
					"http_client": "rule-download",
				},
			},
			"rules":                   routeRules,
			"final":                   final,
			"auto_detect_interface":   true,
			"default_domain_resolver": "ya",
			"default_http_client":     "rule-download",
		},
		"http_clients": []any{
			map[string]any{"tag": "rule-download"},
		},
	}
	// rule_set: geoip-ru only when RU direct; ads rule-sets when clientAdsReject.
	if route, ok := cfg["route"].(map[string]any); ok {
		var sets []any
		if opt.ruDirectOnClient || opt.ruViaCore {
			sets = append(sets, map[string]any{
				"tag": "geoip-ru", "type": "remote", "format": "binary",
				"url": "https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-ru.srs",
				"http_client": "rule-download",
			})
		}
		if opt.clientAdsReject {
			sets = append(sets, clientAdsRuleSetEntries()...)
		}
		if len(sets) == 0 {
			delete(route, "rule_set")
		} else {
			route["rule_set"] = sets
		}
	}
	if cidrs := AdminNodeDirectCIDRs(); len(cidrs) > 0 {
		if route, ok := cfg["route"].(map[string]any); ok {
			if rules, ok := route["rules"].([]any); ok {
				admin := map[string]any{"ip_cidr": cidrs, "outbound": "direct"}
				ins := 3
				if ins > len(rules) {
					ins = len(rules)
				}
				nr := make([]any, 0, len(rules)+1)
				nr = append(nr, rules[:ins]...)
				nr = append(nr, admin)
				nr = append(nr, rules[ins:]...)
				route["rules"] = nr
			}
		}
	}
	AttachClientExperimentalClashAPI(cfg)
	return json.MarshalIndent(cfg, "", "  ")
}

func containsStr(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}


// ShadowrocketJSON helper + URIs (relay first).
func ShadowrocketJSON(e ClientEndpoints) ([]byte, error) {
	if e.UUID == "" {
		return nil, fmt.Errorf("uuid required")
	}
	uris := []string{}
	seen := map[string]bool{}
	add := func(link string) {
		link = strings.TrimSpace(link)
		if link == "" || seen[link] {
			return
		}
		seen[link] = true
		uris = append(uris, link)
	}
	for _, r := range loadOnlineSecondarys() {
		add(ClientLinkForSecondaryLocal(e.Name, e.UUID, r.Host, r.PBK, r.SID, r.SNI))
	}
	if e.SecondaryHost != "" {
		add(ClientLinkForSecondaryLocal(e.Name, e.UUID, e.SecondaryHost, e.SecondaryPBK, e.SecondarySID, e.SecondarySNI))
	}
	if e.CoreHost != "" {
		uris = append(uris, VLESSLink(e.Name, e.UUID))
	}
	doc := map[string]any{
		"remarks": "netductor WL profile",
		"note":    "Primary URI is secondary when online. Keep flow=xtls-rprx-vision. See docs/WL.md.",
		"uris":    uris,
	}
	return json.MarshalIndent(doc, "", "  ")
}

// WriteClientConfigs writes sing-box + shadowrocket helper files under client dir.
func WriteClientConfigs(name, uuid string) error {
	e := ResolveClientEndpoints(name, uuid)
	dir := filepath.Join(Clients(), name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sb, err := SingBoxClientJSONProfile(e, ClientProfileViaSFull)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "sing-box-client.json"), append(sb, 10), 0o600); err != nil {
		return err
	}
	sr, err := ShadowrocketJSON(e)
	if err != nil {
		return err
	}
	_ = os.WriteFile(filepath.Join(dir, "shadowrocket-helper.json"), append(sr, 10), 0o600)
	nl := string([]byte{10})
	var uris string
	if e.SecondaryHost != "" {
		uris += ClientLinkForSecondaryLocal(name, uuid, e.SecondaryHost, e.SecondaryPBK, e.SecondarySID, e.SecondarySNI) + nl
	}
	uris += VLESSLink(name, uuid) + nl
	_ = os.WriteFile(filepath.Join(dir, "shadowrocket-uris.txt"), []byte(uris), 0o600)
	vless := PreferredVLESSLink(name, uuid)
	_ = os.WriteFile(filepath.Join(dir, "link-vless.txt"), []byte(vless+nl), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "link.txt"), []byte(vless+nl), 0o600)
	core := VLESSLink(name, uuid)
	_ = os.WriteFile(filepath.Join(dir, "link-vless-core.txt"), []byte(core+nl), 0o600)
	_ = WriteShadowrocketRoutingFile(filepath.Join(dir, "shadowrocket-routing.conf"))
	// subscription intentionally not advertised; dual single links only
	_ = os.Remove(filepath.Join(dir, "subscription.txt"))
	_ = os.Remove(filepath.Join(dir, "subscription.b64"))
	_ = os.Remove(filepath.Join(dir, "qr-subscription.png"))
	return nil
}

// WriteShadowrocketRoutingFile writes default (operator-mobile) SR Config.
func WriteShadowrocketRoutingFile(path string) error {
	return WriteShadowrocketRoutingFileProfile(path, SRProfileOperatorMobile)
}

// WriteShadowrocketRoutingFileProfile writes SR Config for a named profile.
func WriteShadowrocketRoutingFileProfile(path, profile string) error {
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	return os.WriteFile(path, []byte(BuildShadowrocketRoutingConfProfile(profile)), 0o644)
}
