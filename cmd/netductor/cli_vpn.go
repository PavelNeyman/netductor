package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/PavelNeyman/netductor/internal/audit"
	"github.com/PavelNeyman/netductor/internal/cli18n"

	"github.com/PavelNeyman/netductor/internal/edge"
	"github.com/PavelNeyman/netductor/internal/secondary"
	"github.com/PavelNeyman/netductor/internal/session"
	"github.com/PavelNeyman/netductor/internal/vpn"
)

func runVPN(args []string) {
	o := parseCLIOpts(args)
	if len(o.Rest) == 0 || o.Help {
		fmt.Fprintln(os.Stderr, cli18n.T("vpn.usage"))
		fmt.Fprintln(os.Stderr, "flags: --json (list)")
		os.Exit(2)
	}
	cmd := o.Rest[0]
	rest := o.Rest[1:]
	switch cmd {
	case "uplink-ab":
		// netductor vpn uplink-ab status|enable [user...]|disable
		sub := "status"
		if len(rest) > 0 {
			sub = rest[0]
		}
		switch sub {
		case "status", "list":
			st := vpn.StatusUplinkAB()
			if o.JSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				_ = enc.Encode(st)
			} else {
				fmt.Printf("uplink-ab enabled=%v users=%v\n", st["enabled"], st["users"])
				fmt.Printf("  forward %v\n", st["profiles"])
				fmt.Printf("  reverse_enabled=%v reverse %v\n", st["reverse_enabled"], st["reverse_profiles"])
				fmt.Printf("  primary_public_ip=%v wg_rev_ready=%v endpoint=%v\n", st["primary_public_ip"], st["wg_rev_ready"], st["wg_rev_endpoint"])
				fmt.Printf("  revbridge %v\n", st["revbridge"])
				fmt.Printf("  config %s\n", st["config"])
			}
		case "enable":
			users := rest[1:]
			if err := vpn.EnableUplinkAB(users...); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println("uplink-ab enabled")
			st := vpn.StatusUplinkAB()
			fmt.Printf("  profiles %v\n", st["profiles"])
		case "disable":
			if err := vpn.DisableUplinkAB(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println("uplink-ab disabled")
		default:
			fmt.Fprintln(os.Stderr, "usage: netductor vpn uplink-ab status|enable [user...]|disable")
			os.Exit(2)
		}
	case "ensure-relay-uplink":
		uuid, err := vpn.EnsureRelayUplink()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("relay-uplink", uuid)
		if err := vpn.ApplyConfig(); err != nil {
			fmt.Fprintln(os.Stderr, "apply:", err)
			os.Exit(1)
		}
	case "policy":
		// vpn policy get|set <name> …  (alias of policy user)
		runPolicyCLI(append([]string{"user"}, rest...))
	case "list":
		users, err := vpn.List()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if o.JSON {
			type row struct {
				Name, Enabled, UUID, Note, Created string
			}
			var rows []row
			for _, u := range users {
				if vpn.IsEdgeUser(u.Name) {
					continue
				}
				en := "off"
				if u.Enabled {
					en = "on"
				}
				rows = append(rows, row{u.Name, en, u.UUID, u.Note, u.Created})
			}
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(map[string]any{"users": rows})
			return
		}
		for _, u := range users {
			if vpn.IsEdgeUser(u.Name) {
				continue
			}
			en := "off"
			if u.Enabled {
				en = "on"
			}
			fmt.Printf("%s\t%s\t%s\t%s\t%s\n", u.Name, en, u.UUID, u.Note, u.Created)
		}
	case "rename":
		if len(rest) < 2 {
			fmt.Fprintln(os.Stderr, cli18n.T("vpn.usage.rename"))
			os.Exit(2)
		}
		out, err := vpn.Rename(rest[0], rest[1])
		fmt.Println(out)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		audit.Log("cli", "vpn.rename", rest[0], rest[1])
	case "add":
		if len(rest) < 1 {
			fmt.Fprintln(os.Stderr, cli18n.T("vpn.name_required"))
			os.Exit(2)
		}
		note := ""
		if len(rest) > 1 {
			note = rest[1]
		}
		out, err := vpn.Add(rest[0], note)
		fmt.Println(out)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		audit.Log("cli", "vpn.add", rest[0], note)
	case "note":
		if len(rest) < 1 {
			os.Exit(2)
		}
		note := ""
		if len(rest) > 1 {
			note = rest[1]
		}
		out, err := vpn.Note(rest[0], note)
		fmt.Println(out)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "disable", "enable", "revoke":
		if len(rest) < 1 {
			os.Exit(2)
		}
		var out string
		var err error
		switch cmd {
		case "disable":
			out, err = vpn.Disable(rest[0])
		case "enable":
			out, err = vpn.Enable(rest[0])
		case "revoke":
			out, err = vpn.Revoke(rest[0])
		}
		fmt.Println(out)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "client-config":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, cli18n.T("vpn.usage.client_config"))
			os.Exit(2)
		}
		name := args[1]
		users, _ := vpn.ListNative()
		var uuid string
		for _, u := range users {
			if u.Name == name {
				uuid = u.UUID
				break
			}
		}
		if uuid == "" {
			fmt.Fprintln(os.Stderr, cli18n.T("vpn.user_not_found"))
			os.Exit(1)
		}
		if err := vpn.WriteClientConfigs(name, uuid); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(filepath.Join(vpn.Clients(), name))
	case "sr-config", "sr-profile":
		// netductor vpn sr-config [operator-mobile|operator-fullproxy|family] [-o path]
		profile := vpn.SRProfileOperatorMobile
		outPath := ""
		for i := 0; i < len(rest); i++ {
			a := rest[i]
			if a == "-o" || a == "--output" {
				if i+1 < len(rest) {
					i++
					outPath = rest[i]
				}
				continue
			}
			if a == "list" {
				for _, m := range vpn.SRProfiles() {
					fmt.Printf("%s\t%s\t%s\n", m.ID, m.LabelEN, m.HelpEN)
				}
				return
			}
			if !strings.HasPrefix(a, "-") {
				profile = a
			}
		}
		profile = vpn.NormalizeSRProfile(profile)
		body := vpn.BuildShadowrocketRoutingConfProfile(profile)
		if outPath != "" {
			if err := vpn.WriteShadowrocketRoutingFileProfile(outPath, profile); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println(outPath)
			return
		}
		fmt.Print(body)
	case "client-ads", "ads-lists":
		// netductor vpn client-ads update|status
		sub := "status"
		if len(rest) > 0 {
			sub = rest[0]
		}
		switch sub {
		case "update", "refresh", "fetch":
			n, err := vpn.UpdateClientAdsLists()
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Printf("client-ads updated domains=%d %s\n", n, vpn.ClientAdsStatus())
		case "status", "ls":
			fmt.Println(vpn.ClientAdsStatus())
		default:
			fmt.Fprintln(os.Stderr, "usage: netductor vpn client-ads update|status")
			os.Exit(2)
		}
	case "client-profiles", "sb-profiles":
		for _, m := range vpn.ClientProfiles() {
			op := "all"
			if m.Operator {
				op = "operator"
			}
			fmt.Printf("%s\t%s\t%s\t%s\n", m.ID, op, m.LabelEN, m.HelpEN)
		}
	case "egress-preview", "sub-preview", "migration-preview":
		rows, issues, pref := vpn.MigrationEgressPreview()
		jsonOut := o.JSON
		for _, a := range rest {
			if a == "--json" {
				jsonOut = true
			}
		}
		if jsonOut {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(map[string]any{"preferred_secondary_ip": pref, "sub_order": rows, "parity_issues": issues})
		} else {
			fmt.Printf("preferred_secondary_ip=%s sub_candidates=%d issues=%d\n", pref, len(rows), len(issues))
			for _, r := range rows {
				mark := ""
				if r.Preferred {
					mark = " preferred"
				}
				fmt.Printf("  #%d ip=%s host=%s region=%s uplink=%v pbk_len=%d sid_len=%d sni=%s%s\n",
					r.Order, r.PublicIP, r.Host, r.Region, r.UplinkOK, r.PBKLen, r.SIDLen, r.SNI, mark)
			}
			for _, is := range issues {
				fmt.Printf("  ISSUE peer=%s ip=%s state=%s: %s\n", is.PeerID, is.PublicIP, is.State, is.Reason)
			}
			if len(rows) == 0 {
				fmt.Fprintln(os.Stderr, "no /sub egress candidates (need online agent + Reality + singbox_ok)")
			}
		}
		// Fail closed only when the ACTIVE egress is broken or nothing is advertised.
		// prepared/ready gaps during dual-secondary migration are expected until promote.
		fail := len(rows) == 0
		for _, is := range issues {
			if strings.EqualFold(is.State, "active") {
				fail = true
				break
			}
		}
		if fail {
			os.Exit(1)
		}
	case "link":

		if len(rest) < 1 {
			os.Exit(2)
		}
		kind := "vless"
		if len(rest) > 1 {
			kind = rest[1]
		}
		name := rest[0]
		var s string
		var ok bool
		switch kind {
		case "sub", "subscription", "sub64", "b64":
			fmt.Fprintln(os.Stderr, cli18n.T("vpn.sub_removed"))
			os.Exit(2)
		case "core":
			s, ok = vpn.ReadClient(name, "link-vless-core.txt", "link-vless.txt", "link.txt")
		case "hy2":
			s, ok = vpn.ReadClient(name, "link-hy2.txt")
		case "vless":
			// fall through to preferred (secondary-first)
			fallthrough
		default:
			// preferred: secondary VLESS when online, else core
			r, err := vpn.ListNative()
			if err == nil {
				for _, u := range r {
					if u.Name == name {
						vless := vpn.PreferredVLESSLink(name, u.UUID)
						via := "core"
						if e := vpn.ResolveClientEndpoints(name, u.UUID); e.SecondaryHost != "" {
							via = "secondary:" + e.SecondaryHost
						}
						fmt.Println(vless)
						if via != "core" {
							fmt.Fprintln(os.Stderr, cli18n.T("vpn.via", via))
						}
						if kind == "full" || kind == "all" {
							if core, ok2 := vpn.ReadClient(name, "link-vless-core.txt"); ok2 {
								fmt.Println(strings.TrimSpace(core))
							}
							if hy, ok2 := vpn.ReadClient(name, "link-hy2.txt"); ok2 {
								fmt.Println(strings.TrimSpace(hy))
							}
						}
						return
					}
				}
			}
			s, ok = vpn.ReadClient(name, "subscription.txt", "link.txt")
		}
		if kind == "vless" || kind == "hy2" {
			if !ok {
				fmt.Fprintln(os.Stderr, cli18n.T("vpn.not_found"))
				os.Exit(1)
			}
			fmt.Println(s)
			return
		}
		if !ok {
			fmt.Fprintln(os.Stderr, cli18n.T("vpn.not_found"))
			os.Exit(1)
		}
		fmt.Println(s)
	case "refresh-links":
		only := ""
		if len(rest) > 0 {
			only = rest[0]
		}
		n, err := vpn.RefreshLinks(only)
		fmt.Printf(cli18n.T("vpn.refreshed")+"\n", n)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "wl-check":
		ip := ""
		if len(rest) > 0 {
			ip = rest[0]
		}
		var r vpn.WLCheckResult
		if ip == "" {
			r = vpn.CheckSelfPublicIP()
		} else {
			r = vpn.CheckWhitelistIP(ip)
		}
		b, _ := json.MarshalIndent(r, "", "  ")
		fmt.Println(string(b))
	case "mismatch":
		st := vpn.CollectMismatch(30)
		fmt.Println(vpn.FormatMismatchText(st))
		fmt.Println(cli18n.T("vpn.secondary_hdr"))
		for _, d := range secondary.List() {
			if d.MismatchTotal == 0 && len(d.MismatchByIP) == 0 {
				continue
			}
			fmt.Printf("%s %s total=%d %v\n", d.ID, d.PublicIP, d.MismatchTotal, d.MismatchByIP)
		}
	case "set-sni":
		if len(rest) < 1 {
			fmt.Fprintln(os.Stderr, cli18n.T("vpn.usage.set_sni"))
			os.Exit(2)
		}
		sniName := rest[0]
		for _, p := range vpn.ListSNIPresets() {
			if p.Name == sniName {
				sniName = p.SNI
				break
			}
		}
		if err := vpn.SetSNI(sniName); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		secondary.BumpConfigVer()
		fmt.Println(cli18n.T("vpn.sni_set", sniName))
	case "sni-import":
		url := ""
		if len(rest) > 0 {
			url = rest[0]
		}
		n, err := vpn.ImportSNIPresetsFromURL(url)
		fmt.Printf(cli18n.T("vpn.presets")+"\n", n)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "sni":
		fmt.Println(cli18n.T("vpn.active", vpn.ActiveSNI()))
		for _, p := range vpn.ListSNIPresets() {
			mark := ""
			if p.SNI == vpn.ActiveSNI() {
				mark = " *"
			}
			fmt.Printf("%s\t%s\t%s%s\n", p.Name, p.SNI, p.Note, mark)
		}
	case "apply":
		dry := false
		for _, a := range rest {
			if a == "--dry-run" || a == "-n" {
				dry = true
			}
		}
		if dry {
			msg, err := vpn.ApplyConfigDryRun()
			fmt.Println(msg)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
		secondary.BumpConfigVer()
		if err := vpn.ApplyConfig(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(cli18n.T("vpn.config_applied"))
	case "kind":
		if len(rest) < 2 {
			fmt.Fprintln(os.Stderr, "usage: netductor vpn kind <name> user|device")
			os.Exit(2)
		}
		if err := vpn.SetKind(rest[0], rest[1]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("kind", rest[0], "=", rest[1], "(uuid unchanged)")
	case "session":
		if len(rest) > 0 && (rest[0] == "list" || rest[0] == "ls") {
			for _, s := range session.List() {
				fmt.Printf("%s\tremaining=%s\texp=%d\tlabel=%s\tip=%s\n", s.HashPrefix, s.Remaining, s.Exp, s.Label, s.IP)
			}
			return
		}
		if len(rest) > 0 && rest[0] == "revoke-all" {
			_ = session.RevokeAll()
			fmt.Println(cli18n.T("vpn.revoked_all"))
			return
		}
		hours := 72
		if len(rest) > 0 {
			fmt.Sscanf(rest[0], "%d", &hours)
		}
		tok, exp, err := vpn.CreateSession(hours)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(tok)
		fmt.Fprintf(os.Stderr, cli18n.T("vpn.expires")+"\n", exp, hours)
	case "edge-list":
		runEdgeList(false)
	case "edge-cmd":
		if len(rest) < 2 {
			fmt.Fprintln(os.Stderr, cli18n.T("vpn.usage.edge_cmd"))
			os.Exit(2)
		}
		arg := ""
		if len(rest) > 2 {
			arg = rest[2]
		}
		id := edge.EnqueueCmd(rest[0], rest[1], arg)
		fmt.Println(id)
	case "api-bind":
		mode := "localhost"
		ufw := false
		for _, a := range rest {
			if a == "--ufw" {
				ufw = true
				continue
			}
			mode = a
		}
		if err := vpn.APIBind(mode, ufw); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "sub-prune":
		dry := false
		for _, a := range rest {
			if a == "--dry-run" || a == "-n" {
				dry = true
			}
		}
		users, err := vpn.List()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		live := make([]string, 0, len(users))
		for _, u := range users {
			live = append(live, u.Name)
		}
		if dry {
			orphans := vpn.ListOrphanSubUsers(live)
			for _, name := range orphans {
				fmt.Println(name)
			}
			fmt.Printf("orphan_sub_tokens=%d dry-run\n", len(orphans))
			return
		}
		n, err := vpn.PruneOrphanSubTokens(live)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("pruned=%d\n", n)
		if n > 0 {
			audit.Log("cli", "vpn.sub-prune", fmt.Sprintf("%d", n), "")
		}
	default:
		fmt.Fprintln(os.Stderr, "unknown vpn subcommand")
		os.Exit(2)
	}
}
