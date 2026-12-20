package operator

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/PavelNeyman/netductor/internal/deploy"
	"github.com/PavelNeyman/netductor/internal/edge"
	"github.com/PavelNeyman/netductor/internal/ndconfig"
)

// FieldGetter abstracts TUI fieldVal / maps.
type FieldGetter func(key string) string

func guestSSIDVisible(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "1", "true", "yes", "hidden", "hide":
		return false
	default:
		// empty, "0", "false", "no", "visible" → broadcast SSID
		return true
	}
}

func yesish(s string) bool {
	s = strings.TrimSpace(strings.ToLower(s))
	return s == "y" || s == "yes" || s == "1" || s == "true" || s == "on" || s == "да"
}

func orDefault(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}

func expandHome(p string) string {
	p = strings.TrimSpace(p)
	if strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, p[2:])
	}
	return p
}

// PrimaryFromFields maps wizard/CLI-style keys to PrimarySpec.
func PrimaryFromFields(get FieldGetter) PrimarySpec {
	s := PrimarySpec{
		Host:              strings.TrimSpace(get("host")),
		User:              orDefault(get("user"), "root"),
		Password:          get("password"),
		GenerateKey:       yesish(orDefault(get("gen_key"), "yes")),
		SSHPrivateKey:     expandHome(orDefault(get("key_path"), "~/.ssh/netductor_primary")),
		KeyPassphrase:     get("key_pass"),
		SNI:               orDefault(get("sni"), ndconfig.DefaultSNI()),
		DomainBase:        strings.TrimSpace(get("domain_base")),
		DomainPrimary:     strings.TrimSpace(get("domain_primary")),
		DomainVPN:         strings.TrimSpace(get("domain_vpn")),
		DomainRedirect:    strings.TrimSpace(get("domain_redirect")),
		DomainEmail:       strings.TrimSpace(get("le_email")),
		DomainCFProxy:     yesish(get("cf_proxy")),
		SSHPort:           atoiDefault(get("ssh_port"), 0),
		RedirectHTTPSPort: strings.TrimSpace(get("redirect_https_port")),
		AgentMTLSPort:     strings.TrimSpace(get("agent_mtls_port")),
		LampacPort:        strings.TrimSpace(get("lampac_port")),
		WithLampac:        yesish(get("with_lampac")),
		WithGitRegistry:   yesish(get("with_git")),
		TelegramToken:     strings.TrimSpace(get("tg_token")),
		TelegramAdminID:   strings.TrimSpace(get("tg_admin")),
		Version:           deploy.Release,
	}
	ApplyDomainFlags(&s)
	return s
}

// SecondaryFromFields maps keys: host/sec_host, user, password/sec_password, sni, key_pass
func SecondaryFromFields(get FieldGetter) SecondarySpec {
	host := strings.TrimSpace(get("sec_host"))
	if host == "" {
		host = strings.TrimSpace(get("host"))
	}
	pass := get("sec_password")
	if pass == "" {
		pass = get("password")
	}
	mode := strings.ToLower(strings.TrimSpace(get("ssh_mode")))
	passSet := strings.TrimSpace(pass) != ""
	keySet := strings.TrimSpace(get("secondary_ssh_key")) != ""
	// Do not hide ambiguous credentials. Empty mode + both → leave empty so ResolveSecondarySSH errors.
	if mode == "" && !(passSet && keySet) {
		if keySet && !passSet {
			mode = "resume"
		} else {
			mode = "initial"
		}
	}
	return SecondarySpec{
		SecondaryHost:        host,
		SecondaryUser:        orDefault(get("user"), "root"),
		SecondaryPass:        pass,
		SecondarySSHKey:      get("secondary_ssh_key"),
		SSHMode:              mode,
		PrimarySSHPort:       mustSSHPort(get("primary_ssh_port")),
		PeerID:               get("peer_id"),
		Region:              get("region"),
		SNI:                  orDefault(get("sni"), "api.vk.me"),
		PrimaryKeyPassphrase: get("key_pass"),
	}
}

// FleetFromFields maps Fleet wizard fields.
func FleetFromFields(get FieldGetter) FleetSpec {
	p := PrimaryFromFields(get)
	sec := SecondaryFromFields(get)
	sec.PrimaryKeyPassphrase = p.KeyPassphrase
	if sec.SNI == "" {
		sec.SNI = p.SNI
	}
	return FleetSpec{
		DoPrimary:   yesish(orDefault(get("do_primary"), "yes")),
		DoSecondary: yesish(orDefault(get("do_secondary"), "yes")),
		DoBuild:     yesish(orDefault(get("do_build"), "no")),
		Build: BuildHostFleetSpec{
			Host: get("build_host"), User: orDefault(get("build_user"), "root"),
			Password: get("build_password"), Label: orDefault(get("build_label"), "build-1"),
		},
		Primary:   p,
		Secondary: sec,
	}
}

// ValidHost rejects empty, overlong, option-like, and non hostname/IP targets (SSH safety).
func ValidHost(h string) bool {
	h = strings.TrimSpace(h)
	if h == "" || len(h) > 253 {
		return false
	}
	if strings.HasPrefix(h, "-") {
		return false
	}
	if strings.ContainsAny(h, " \t\n\r;|&$`\"'\\<>(){}[]*?!#%") {
		return false
	}
	if ip := net.ParseIP(h); ip != nil {
		return true
	}
	if strings.HasPrefix(h, ".") || strings.HasSuffix(h, ".") || strings.Contains(h, "..") {
		return false
	}
	for _, part := range strings.Split(h, ".") {
		if part == "" || len(part) > 63 {
			return false
		}
		if strings.HasPrefix(part, "-") || strings.HasSuffix(part, "-") {
			return false
		}
		for _, r := range part {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' {
				return false
			}
		}
	}
	return true
}

// ValidUser allows only safe remote account names for user@host.
func ValidUser(u string) bool {
	u = strings.TrimSpace(u)
	if u == "" || len(u) > 64 {
		return false
	}
	if strings.HasPrefix(u, "-") {
		return false
	}
	for _, r := range u {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' {
			continue
		}
		return false
	}
	return true
}

// ValidDeviceID restricts edge device ids used in remote paths (no path traversal).
func ValidDeviceID(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

// EdgeFromFields maps OpenWrt wizard keys → EdgeSpec.
// Keys: router, password, id, arch, server, net, lan_ip, wifi_ssid, wifi_key, wan_proto, guest, key_pass
// Primary* filled by caller from TUI settings when empty.
func EdgeFromFields(get FieldGetter) EdgeSpec {
	ssid24 := strings.TrimSpace(get("wifi_ssid_24"))
	if ssid24 == "" {
		ssid24 = strings.TrimSpace(get("wifi_ssid"))
	}
	key24 := get("wifi_key_24")
	if key24 == "" {
		key24 = get("wifi_key")
	}
	ssid5 := strings.TrimSpace(get("wifi_ssid_5"))
	key5 := get("wifi_key_5")
	return EdgeSpec{
		RouterHost:   strings.TrimSpace(get("router")),
		RouterUser:   orDefault(get("user"), "root"),
		RouterPass:   get("password"),
		SkipRootPass: yesish(get("skip_root_pass")),
		NewRootPassword: func() string {
			if yesish(get("skip_root_pass")) {
				return ""
			}
			return strings.TrimSpace(get("new_root_password"))
		}(),
		DeviceID:             strings.TrimSpace(get("id")),
		AgentArch:            orDefault(get("arch"), "auto"),
		ServerURL:            strings.TrimSpace(get("server")),
		NetConfigure:         yesish(get("net")),
		LANIP:                strings.TrimSpace(get("lan_ip")),
		LANMask:              strings.TrimSpace(get("lan_mask")),
		DHCPStart:            strings.TrimSpace(get("dhcp_start")),
		DHCPLimit:            strings.TrimSpace(get("dhcp_limit")),
		WiFiSSID24:           ssid24,
		WiFiKey24:            key24,
		WiFiSSID5:            ssid5,
		WiFiKey5:             key5,
		WANProto:             orDefault(get("wan_proto"), "dhcp"),
		WANIP:                strings.TrimSpace(get("wan_ip")),
		WANMask:              strings.TrimSpace(get("wan_mask")),
		WANGateway:           strings.TrimSpace(get("wan_gateway")),
		WANDNS:               strings.TrimSpace(get("wan_dns")),
		PPPoEUser:            get("pppoe_user"),
		PPPoEPass:            get("pppoe_pass"),
		PPPoEService:         get("pppoe_service"),
		PPPoEAC:              get("pppoe_ac"),
		GuestEnable:          yesish(get("guest")),
		GuestVisible:         guestSSIDVisible(get("guest_hidden")),
		GuestHideExplicit:    strings.TrimSpace(get("guest_hidden")) != "",
		GuestSSID:            strings.TrimSpace(get("guest_ssid")),
		GuestPIN:             get("guest_pin"),
		GuestPSK:             get("guest_psk"),
		PrimaryKeyPassphrase: get("key_pass"),
		Reboot:               yesish(get("reboot")),
		Preset:               strings.TrimSpace(get("preset")),
		DryRun:               yesish(get("dry_run")),
		ExpandFS:             yesish(get("expand_fs")),
		OverlayExt:           yesish(get("overlay_ext")),
		Selection: edge.ModuleSelection{
			Advanced: yesish(get("advanced")),
			Enabled: map[string]bool{
				"overlay_ext": yesish(get("overlay_ext")),
				"usb_format":  yesish(get("usb_format")),
			},
		},
	}
}

func atoiDefault(s string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return n
}

// BuildHostFromFields maps wizard keys → BuildHostSpec.
func BuildHostFromFields(get FieldGetter) BuildHostSpec {
	return BuildHostSpec{
		PrimaryHost:          strings.TrimSpace(get("primary_host")),
		PrimaryUser:          orDefault(get("primary_user"), "root"),
		PrimaryKey:           expandHome(orDefault(get("primary_key"), get("key_path"))),
		PrimaryKeyPassphrase: get("key_pass"),
		BuildHost:            strings.TrimSpace(get("host")),
		BuildUser:            orDefault(get("user"), "root"),
		BuildPass:            get("password"),
		BuildSSHKey:          expandHome(get("build_key")),
		Label:                orDefault(get("label"), "build-1"),
		OperatorPubKey:       strings.TrimSpace(get("operator_pub")),
		PrimaryURL:           strings.TrimSpace(get("primary_url")),
	}
}

// ParseSSHPort: empty means default (0). Any other value must be an integer 1-65535.
// "22abc" is rejected; it is not 22.
func ParseSSHPort(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("invalid SSH port %q (need 1-65535)", s)
	}
	return n, nil
}

func mustSSHPort(s string) int {
	n, err := ParseSSHPort(s)
	if err != nil {
		return -1 // sentinel: caller must check
	}
	return n
}
