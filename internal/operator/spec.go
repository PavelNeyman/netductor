// Package operator is the Mac/workstation use-case layer.
// CLI and TUI must call these functions only — not assemble deploy logic themselves.
package operator

import (
	"strings"

	"github.com/PavelNeyman/netductor/internal/deploy"
	"github.com/PavelNeyman/netductor/internal/edge"
)

// PrimarySpec is the deploy-primary use-case input (shared by CLI/TUI/Web).
type PrimarySpec struct {
	Host              string
	User              string
	Password          string
	SSHPrivateKey     string
	GenerateKey       bool
	KeyPassphrase     string
	Version           string
	TelegramToken     string
	TelegramAdminID   string
	SNI               string
	DomainBase        string
	DomainHTTP        bool
	DomainLE          bool
	DomainCFProxy     bool
	DomainEmail       string
	DomainPrimary     string
	DomainVPN         string
	DomainRedirect    string
	SSHPort           int // harden listen port; 0 = ndconfig default 52222
	RedirectHTTPSPort string
	AgentMTLSPort     string
	LampacPort        string
	SkipInstall       bool
	WithLampac        bool
	WithGitRegistry   bool
}

// SecondarySpec is the deploy-secondary use-case input.
// JSON tags match Web /v1/secondary and job params (snake_case).
type SecondarySpec struct {
	PrimaryHost          string `json:"primary_host"`
	PrimaryUser          string `json:"primary_user"`
	PrimaryKey           string `json:"primary_key"`
	PrimaryKeyPassphrase string `json:"primary_key_passphrase"`
	SecondaryHost        string `json:"secondary_host"`
	SecondaryUser        string `json:"secondary_user"`
	SecondaryPass        string `json:"secondary_password"`
	SecondarySSHKey      string `json:"secondary_ssh_key"`
	SSHMode              string `json:"ssh_mode"` // initial | resume
	PrimarySSHPort       int    `json:"primary_ssh_port"`
	PeerID               string `json:"peer_id"`
	Region               string `json:"region"`
	SNI                  string `json:"sni"`
	OperatorPubKey       string `json:"operator_pubkey"`
	// ForceReinstall: after offline fingerprint check + ssh-hosts forget — wipe Go TOFU on dial.
	ForceReinstall bool `json:"force_reinstall"`
	Promote        bool `json:"promote"`
}

// FleetSpec runs ordered primary then secondary (Mac operator).
type FleetSpec struct {
	DoPrimary   bool
	DoSecondary bool
	DoBuild     bool
	Primary     PrimarySpec
	Secondary   SecondarySpec
	Build       BuildHostFleetSpec
}

// BuildHostFleetSpec is optional CI host in fleet deploy.
type BuildHostFleetSpec struct {
	Host     string
	User     string
	Password string
	Label    string
}

func (p PrimarySpec) toDeploy() deploy.PrimaryOpts {
	return deploy.PrimaryOpts{
		Host: p.Host, User: p.User, Password: p.Password,
		SSHPrivateKey: p.SSHPrivateKey, GenerateKey: p.GenerateKey, KeyPassphrase: p.KeyPassphrase,
		Version: p.Version, TelegramToken: p.TelegramToken, TelegramAdminID: p.TelegramAdminID,
		SNI: p.SNI, DomainBase: p.DomainBase, DomainHTTP: p.DomainHTTP, DomainLE: p.DomainLE,
		DomainCFProxy: p.DomainCFProxy, DomainEmail: p.DomainEmail,
		DomainPrimary: p.DomainPrimary, DomainVPN: p.DomainVPN, DomainRedirect: p.DomainRedirect,
		SSHPort: p.SSHPort, RedirectHTTPSPort: p.RedirectHTTPSPort,
		AgentMTLSPort: p.AgentMTLSPort, LampacPort: p.LampacPort,
		SkipInstall: p.SkipInstall,
		WithLampac:  p.WithLampac, WithGitRegistry: p.WithGitRegistry,
	}
}

func (s SecondarySpec) toDeploy() deploy.SecondaryOpts {
	return deploy.SecondaryOpts{
		PrimaryHost: s.PrimaryHost, PrimaryUser: s.PrimaryUser, PrimaryKey: s.PrimaryKey,
		PrimaryKeyPassphrase: s.PrimaryKeyPassphrase, PrimarySSHPort: s.PrimarySSHPort,
		SecondaryHost: s.SecondaryHost, Region: s.Region, SecondaryUser: s.SecondaryUser,
		SecondaryPass: s.SecondaryPass, SecondarySSHKey: s.SecondarySSHKey,
		SSHMode: s.SSHMode,
		SNI:     s.SNI, OperatorPubKey: s.OperatorPubKey, ViaPrimary: false,
		ForceReinstall: s.ForceReinstall,
		Promote:        s.Promote,
		PeerID:         s.PeerID,
	}
}

// ApplyDomainFlags sets DomainLE/HTTP when email is present and primary host is explicit.
func ApplyDomainFlags(p *PrimarySpec) {
	email := strings.TrimSpace(p.DomainEmail)
	primary := strings.TrimSpace(p.DomainPrimary)
	if email != "" && primary != "" {
		p.DomainLE = true
		p.DomainHTTP = false
		p.DomainEmail = email
		return
	}
	if email != "" && primary == "" {
		// LE without explicit primary is invalid — caller must set DomainPrimary.
		p.DomainLE = false
	}
	if strings.TrimSpace(p.DomainRedirect) != "" && !p.DomainLE {
		p.DomainHTTP = true
	}
}

// BuildHostSpec — dedicated CI VPS from operator machine (not from primary).
type BuildHostSpec struct {
	PrimaryHost          string
	PrimaryUser          string
	PrimaryKey           string
	PrimaryKeyPassphrase string
	BuildHost            string
	BuildUser            string
	BuildPass            string
	BuildSSHKey          string
	Label                string
	OperatorPubKey       string
	PrimaryURL           string
}

func (s BuildHostSpec) toDeploy() deploy.BuildHostOpts {
	return deploy.BuildHostOpts{
		PrimaryHost: s.PrimaryHost, PrimaryUser: s.PrimaryUser,
		PrimaryKey: s.PrimaryKey, PrimaryKeyPassphrase: s.PrimaryKeyPassphrase,
		BuildHost: s.BuildHost, BuildUser: s.BuildUser, BuildPass: s.BuildPass,
		BuildSSHKey: s.BuildSSHKey, Label: s.Label, OperatorPubKey: s.OperatorPubKey,
		PrimaryURL: s.PrimaryURL,
	}
}

// EdgeSpec — OpenWrt / RPi from operator machine.
type EdgeSpec struct {
	PrimaryHost                                  string
	PrimaryUser                                  string
	PrimaryKey                                   string
	PrimaryKeyPassphrase                         string
	RouterHost                                   string
	RouterUser                                   string
	RouterPass                                   string
	NewRootPassword                              string
	SkipRootPass                                 bool
	DeviceID                                     string
	ServerURL                                    string
	Version                                      string
	AgentArch                                    string
	NetConfigure                                 bool
	LANIP, LANMask                               string
	DHCPStart, DHCPLimit                         string
	WiFiSSID, WiFiKey                            string
	WiFiSSID24, WiFiKey24                        string
	WiFiSSID5, WiFiKey5                          string
	GuestEnable                                  bool
	GuestSSID, GuestPIN, GuestPSK                string
	GuestVisible                                 bool
	GuestHideExplicit                            bool // guest_hidden param was set (M24)
	BootstrapToken                               string
	OperatorPubKey                               string
	MTLSCAFile, MTLSCertFile, MTLSKeyFile        string
	WANProto, WANIP, WANMask, WANGateway, WANDNS string
	PPPoEUser, PPPoEPass, PPPoEService, PPPoEAC  string
	Reboot                                       bool
	Preset                                       string
	DryRun                                       bool
	DryRunJSON                                   bool
	Selection                                    edge.ModuleSelection
	ExpandFS                                     bool
	OverlayExt                                   bool
	Log                                          func(string) `json:"-"`
}

func (e EdgeSpec) toDeploy() deploy.EdgeOpts {
	return deploy.EdgeOpts{
		PrimaryHost: e.PrimaryHost, PrimaryUser: e.PrimaryUser, PrimaryKey: e.PrimaryKey,
		PrimaryKeyPassphrase: e.PrimaryKeyPassphrase,
		RouterHost:           e.RouterHost, RouterUser: e.RouterUser, RouterPass: e.RouterPass,
		NewRootPassword: e.NewRootPassword,
		SkipRootPass:    e.SkipRootPass,
		DeviceID:        e.DeviceID, ServerURL: e.ServerURL, Version: e.Version, AgentArch: e.AgentArch,
		NetConfigure: e.NetConfigure, LANIP: e.LANIP, LANMask: e.LANMask,
		DHCPStart: e.DHCPStart, DHCPLimit: e.DHCPLimit,
		WiFiSSID: e.WiFiSSID, WiFiKey: e.WiFiKey,
		WiFiSSID24: e.WiFiSSID24, WiFiKey24: e.WiFiKey24,
		WiFiSSID5: e.WiFiSSID5, WiFiKey5: e.WiFiKey5,
		GuestEnable: e.GuestEnable, GuestSSID: e.GuestSSID, GuestPIN: e.GuestPIN, GuestPSK: e.GuestPSK,
		GuestVisible:      e.GuestVisible,
		GuestHideExplicit: e.GuestHideExplicit,
		BootstrapToken: e.BootstrapToken, MTLSCAFile: e.MTLSCAFile, MTLSCertFile: e.MTLSCertFile, MTLSKeyFile: e.MTLSKeyFile,
		OperatorPubKey: e.OperatorPubKey,
		WANProto:       e.WANProto, WANIP: e.WANIP, WANMask: e.WANMask, WANGateway: e.WANGateway, WANDNS: e.WANDNS,
		PPPoEUser: e.PPPoEUser, PPPoEPass: e.PPPoEPass, PPPoEService: e.PPPoEService, PPPoEAC: e.PPPoEAC,
		Reboot: e.Reboot,
		Preset: e.Preset, DryRun: e.DryRun, DryRunJSON: e.DryRunJSON, Selection: e.Selection, ExpandFS: e.ExpandFS, OverlayExt: e.OverlayExt,
		Log: e.Log,
	}
}
