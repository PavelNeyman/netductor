package main

import (
	"encoding/base64"
	"fmt"
	"github.com/PavelNeyman/netductor/internal/vpn"
	qrcode "github.com/skip2/go-qrcode"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

func formatVPNListPretty(raw string) string {
	nl := string([]byte{10})
	var b strings.Builder
	b.WriteString("<table bordered striped>" + nl)
	b.WriteString("<tr><th>#</th><th>user</th><th>state</th></tr>" + nl)
	n := 0
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 1 {
			parts = strings.Fields(line)
		}
		name := parts[0]
		if name == "relay-uplink" || vpn.IsEdgeUser(name) || vpn.IsDeviceProfile(name) {
			continue
		}
		en := ""
		if len(parts) > 1 {
			en = parts[1]
		}
		n++
		icon := "🟢"
		if en == "off" {
			icon = "🔴"
		}
		b.WriteString(fmt.Sprintf("<tr><td>%d</td><td>%s</td><td>%s %s</td></tr>"+nl, n, esc(name), icon, esc(en)))
	}
	if n == 0 {
		b.WriteString("<tr><td>—</td><td>—</td><td>—</td></tr>" + nl)
	}
	b.WriteString("</table>")
	return b.String()
}

func ensureQRFile(path, payload string) string {
	if payload == "" {
		return ""
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	// Always regenerate — cached PNG may still encode core IP while link is relay.
	if err := qrcode.WriteFile(payload, qrcode.Medium, 512, path); err != nil {
		return ""
	}
	_ = os.Chmod(path, 0o600)
	return path
}

func formatUsersListHTML() string {
	nl := string([]byte{10})
	raw := runVPN("list")
	type row struct{ name, en string }
	var rows []row
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 1 {
			parts = strings.Fields(line)
		}
		if len(parts) < 1 || parts[0] == "" || parts[0] == "relay-uplink" || vpn.IsEdgeUser(parts[0]) || vpn.IsDeviceProfile(parts[0]) {
			continue
		}
		en := ""
		if len(parts) > 1 {
			en = parts[1]
		}
		rows = append(rows, row{parts[0], en})
		if len(rows) >= 25 {
			break
		}
	}
	var b strings.Builder
	b.WriteString("👥 <b>" + esc(T("users")) + "</b>" + nl)
	if getLang() != "en" {
		b.WriteString("<i>🟢 on · 🔴 off · # карточка · ➕ добавить</i>" + nl)
	} else {
		b.WriteString("<i>🟢 on · 🔴 off · # open · ➕ add</i>" + nl)
	}
	b.WriteString("<table bordered striped compact>" + nl)
	b.WriteString("<tr><th>#</th><th>" + T("th_user") + "</th><th></th></tr>" + nl)
	for i, r := range rows {
		icon := "🟢"
		if r.en == "off" {
			icon = "🔴"
		}
		b.WriteString(fmt.Sprintf("<tr><td>%d</td><td>%s</td><td>%s</td></tr>"+nl, i+1, esc(r.name), icon))
	}
	if len(rows) == 0 {
		b.WriteString("<tr><td>—</td><td>—</td><td>—</td></tr>" + nl)
	}
	b.WriteString("</table>" + nl)
	const per = 5
	for i, r := range rows {
		if i%per == 0 {
			if i > 0 {
				b.WriteString(`</tg-button-row>` + nl)
			}
			b.WriteString(`<tg-button-row align="left">`)
		}
		style := "link"
		if r.en != "off" {
			style = "success"
		}
		b.WriteString(fmt.Sprintf(`<tg-button type="callback_data" style="%s" data="u:open:%s">%d</tg-button>`, style, r.name, i+1))
	}
	if len(rows) > 0 {
		b.WriteString(`</tg-button-row>` + nl)
	}
	b.WriteString(`<tg-button-row align="left">`)
	b.WriteString(`<tg-button type="callback_data" style="primary" data="m:vpn_add">➕</tg-button>`)
	b.WriteString(`</tg-button-row>` + nl)
	b.WriteString(`<tg-button-row align="left">` +
		`<tg-button type="callback_data" data="m:presets">` + T("presets_btn") + `</tg-button>` +
		`<tg-button type="callback_data" data="m:canary">` + T("canary_btn") + `</tg-button>` +
		`</tg-button-row>`)
	b.WriteString(`<tg-button-row align="left">` +
		`<tg-button type="callback_data" data="m:vpn_devices">` + T("vpn_devices_btn") + `</tg-button>` +
		`<tg-button type="callback_data" data="m:devices">` + T("devices_btn") + `</tg-button>` +
		`</tg-button-row>`)
	return b.String()
}

func formatDevicesListHTML(page int) string {
	nl := string([]byte{10})
	names := vpn.ListDeviceNames(false)
	state := map[string]string{}
	for _, line := range strings.Split(runVPN("list"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 1 {
			parts = strings.Fields(line)
		}
		if len(parts) < 1 {
			continue
		}
		en := ""
		if len(parts) > 1 {
			en = parts[1]
		}
		state[parts[0]] = en
	}
	const pageSize = 12
	if page < 0 {
		page = 0
	}
	total := len(names)
	pages := (total + pageSize - 1) / pageSize
	if pages == 0 {
		pages = 1
	}
	if page >= pages {
		page = pages - 1
	}
	start := page * pageSize
	end := start + pageSize
	if end > total {
		end = total
	}
	visible := names[start:end]

	var b strings.Builder
	b.WriteString("📺 <b>" + esc(T("vpn_devices_btn")) + "</b>" + nl)
	if getLang() != "en" {
		b.WriteString("<i>Отдельные VLESS/sub (Apple TV…). Не в Users. UUID при смене kind не меняется. # — карточка</i>" + nl)
	} else {
		b.WriteString("<i>Separate VLESS/sub (Apple TV…). Hidden from Users. UUID kept on kind change. # opens card</i>" + nl)
	}
	if total > pageSize {
		b.WriteString(fmt.Sprintf("<i>%s %d/%d · %d</i>"+nl, T("page_label"), page+1, pages, total))
	}
	b.WriteString("<table bordered striped compact>" + nl)
	b.WriteString("<tr><th>#</th><th>" + T("th_device") + "</th><th></th></tr>" + nl)
	for i, n := range visible {
		en := state[n]
		icon := "🟢"
		if en == "off" {
			icon = "🔴"
		}
		num := start + i + 1
		b.WriteString(fmt.Sprintf("<tr><td>%d</td><td>%s</td><td>%s</td></tr>"+nl, num, esc(n), icon))
	}
	if len(visible) == 0 {
		b.WriteString("<tr><td>—</td><td>—</td><td>—</td></tr>" + nl)
	}
	b.WriteString("</table>" + nl)
	const per = 5
	for i, n := range visible {
		if i%per == 0 {
			if i > 0 {
				b.WriteString(`</tg-button-row>` + nl)
			}
			b.WriteString(`<tg-button-row align="left">`)
		}
		style := "link"
		if state[n] != "off" {
			style = "success"
		}
		cb := fmt.Sprintf("u:open:%s", n)
		if len([]byte(cb)) > 64 {
			cb = fmt.Sprintf("m:dev:i:%d:%d", page, i)
		}
		b.WriteString(fmt.Sprintf(`<tg-button type="callback_data" style="%s" data="%s">%d</tg-button>`, style, cb, start+i+1))
	}
	if len(visible) > 0 {
		b.WriteString(`</tg-button-row>` + nl)
	}
	if pages > 1 {
		b.WriteString(`<tg-button-row align="left">`)
		if page > 0 {
			b.WriteString(fmt.Sprintf(`<tg-button type="callback_data" style="primary" data="m:vpn_devices:p:%d">« %d</tg-button>`, page-1, page))
		}
		if page+1 < pages {
			b.WriteString(fmt.Sprintf(`<tg-button type="callback_data" style="primary" data="m:vpn_devices:p:%d">%d »</tg-button>`, page+1, page+2))
		}
		b.WriteString(`</tg-button-row>` + nl)
	}
	b.WriteString(`<tg-button-row align="left"><tg-button type="callback_data" data="m:users">« ` + T("users") + `</tg-button></tg-button-row>`)
	return b.String()
}

// subProfileLabelUI: table value for subscription content profile (not the URL button).
func subProfileLabelUI(prof string) string {
	ru := getLang() != "en"
	switch vpn.NormalizeSubProfile(prof) {
	case vpn.SubPrimary:
		if ru {
			return "primary (ядро / abroad)"
		}
		return "primary (core / abroad)"
	case vpn.SubBoth:
		if ru {
			return "both (egress + primary)"
		}
		return "both (egress + primary)"
	default:
		if ru {
			return "secondary (egress)"
		}
		return "secondary (egress)"
	}
}

func formatUserHubHTML(name string) string {
	nl := string([]byte{10})
	raw := runVPN("list")
	en := "?"
	for _, line := range strings.Split(raw, "\n") {
		parts := strings.Split(strings.TrimSpace(line), "\t")
		if len(parts) == 0 {
			parts = strings.Fields(line)
		}
		if len(parts) > 0 && parts[0] == name {
			if len(parts) > 1 {
				en = parts[1]
			}
			break
		}
	}
	icon := "🟢"
	if en == "off" {
		icon = "🔴"
	}
	lim := vpn.SoftLimitGB(name)
	var b strings.Builder
	b.WriteString("👤 <b>" + esc(name) + "</b>" + nl)
	if getLang() != "en" {
		b.WriteString("<i>🔗 доступ · ✏️ имя · 50/200/∞/N квота · ▶ вкл · ⏸ выкл · 🗑 удалить</i>" + nl)
	} else {
		b.WriteString("<i>🔗 access · ✏️ rename · 50/200/∞/N quota · ▶ on · ⏸ off · 🗑 revoke</i>" + nl)
	}
	b.WriteString("<table bordered striped compact>" + nl)
	b.WriteString("<tr><th>" + T("th_field") + "</th><th>" + T("th_value") + "</th></tr>" + nl)
	b.WriteString("<tr><td>status</td><td>" + icon + " <code>" + esc(en) + "</code></td></tr>" + nl)
	b.WriteString(fmt.Sprintf("<tr><td>limit</td><td><code>%.0f</code> GiB</td></tr>"+nl, lim))
	prof := vpn.SubProfileOf(name)
	b.WriteString(fmt.Sprintf("<tr><td><b>%s</b></td><td><code>%s</code></td></tr>"+nl, T("th_subprof"), esc(subProfileLabelUI(prof))))

	kind := "user"
	if vpn.IsDeviceProfile(name) {
		kind = "device"
	}
	b.WriteString(fmt.Sprintf("<tr><td>kind</td><td><code>%s</code></td></tr>"+nl, kind))

	b.WriteString("</table>" + nl)
	// Rows of ≤5 buttons (TG limit ~8; dense rows drop the message).
	b.WriteString(`<tg-button-row align="left">`)
	b.WriteString(`<tg-button type="callback_data" style="primary" data="u:access:` + name + `:hub">` + T("btn_link") + `</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" style="primary" data="u:access:` + name + `:sub">` + T("btn_sub") + `</tg-button>`)
	// Cycle profile only; current value lives in the table row above (not in button caption).
	b.WriteString(`<tg-button type="callback_data" data="u:subprof:` + name + `">` + T("btn_subprof") + `</tg-button>`)
	b.WriteString(`</tg-button-row>` + nl)
	b.WriteString(`<tg-button-row align="left">`)
	b.WriteString(`<tg-button type="callback_data" data="u:kind:` + name + `:device">📺 device</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" data="u:kind:` + name + `:user">👤 user</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" style="link" data="u:rename:` + name + `">✏️</tg-button>`)
	b.WriteString(`</tg-button-row>` + nl)
	b.WriteString(`<tg-button-row align="left">`)
	b.WriteString(`<tg-button type="callback_data" style="link" data="m:quota:` + name + `:50">50</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" style="link" data="m:quota:` + name + `:200">200</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" style="link" data="m:quota:` + name + `:0">∞</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" style="link" data="m:quota:` + name + `:custom">N</tg-button>`)
	b.WriteString(`</tg-button-row>` + nl)
	b.WriteString(`<tg-button-row align="left">`)
	polLabel := T("pol_btn")
	b.WriteString(`<tg-button type="callback_data" style="primary" data="u:policy:` + name + `">` + polLabel + `</tg-button>`)
	canaryLabel := T("canary_add")
	if vpn.IsCanary(name) {
		canaryLabel = T("canary_rem")
	}
	b.WriteString(`<tg-button type="callback_data" data="u:canary:` + name + `">` + canaryLabel + `</tg-button>`)
	b.WriteString(`</tg-button-row>` + nl)
	b.WriteString(`<tg-button-row align="left">`)
	b.WriteString(`<tg-button type="callback_data" style="success" data="u:enable:` + name + `">▶</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" style="danger" data="u:disable:` + name + `">⏸</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" style="danger" data="u:revoke:` + name + `">🗑</tg-button>`)
	b.WriteString(`</tg-button-row>` + nl)
	return b.String()
}

func accessPayload(name, mode string) (payload string) {
	switch mode {
	case "sub":
		tok, err := vpn.EnsureSubToken(name)
		if err != nil || tok == "" {
			return ""
		}
		base := redirectBase()
		if base == "" {
			return ""
		}
		return strings.TrimRight(base, "/") + "/sub/" + tok
	case "singbox", "sing-box", "sbjson":
		tok, err := vpn.EnsureSubToken(name)
		if err != nil || tok == "" {
			return ""
		}
		base := redirectBase()
		if base == "" {
			return ""
		}
		return strings.TrimRight(base, "/") + "/sub/" + tok + "/sing-box.json"
	case "karingyaml":
		tok, err := vpn.EnsureSubToken(name)
		if err != nil || tok == "" {
			return ""
		}
		base := redirectBase()
		if base == "" {
			return ""
		}
		return strings.TrimRight(base, "/") + "/sub/" + tok + "/karing/operator-mobile.yaml"
	case "core":
		payload = vlessURIDirect(name, true)
		if payload == "" {
			payload = vlessURIDirect(name, false)
		}
	default:
		payload = vlessURIDirect(name, false)
	}
	payload = strings.TrimSpace(strings.Split(payload, "\n")[0])
	if payload == "" || strings.Contains(payload, "not found") || strings.Contains(payload, "exit status") {
		return ""
	}
	return payload
}

// vlessURIDirect builds link in-process (no CLI shell) — stable under rapid TG callbacks.
func vlessURIDirect(name string, core bool) string {
	users, err := vpn.ListNative()
	if err != nil {
		return ""
	}
	var uuid string
	for _, u := range users {
		if u.Name == name {
			uuid = u.UUID
			break
		}
	}
	if uuid == "" {
		return ""
	}
	if core {
		return strings.TrimSpace(vpn.VLESSLink(name, uuid))
	}
	return strings.TrimSpace(vpn.PreferredVLESSLink(name, uuid))
}

// formatAccessRichHTML — body actions only (TG-UI.md). Navigation via reply_markup.
func redirectBase() string {
	for _, k := range []string{"NETDUCTOR_REDIRECT_BASE", "REDIRECT_BASE"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return strings.TrimRight(v, "/")
		}
	}
	// conf may exist even if unit env was not reloaded
	if b, err := os.ReadFile("/etc/netductor/netductor.conf"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			for _, pfx := range []string{"REDIRECT_BASE=", "NETDUCTOR_REDIRECT_BASE="} {
				if strings.HasPrefix(line, pfx) {
					v := strings.TrimSpace(strings.TrimPrefix(line, pfx))
					v = strings.Trim(v, "\"")
					if v != "" {
						return strings.TrimRight(v, "/")
					}
				}
			}
		}
	}
	for _, p := range []string{"/etc/netductor/secrets/redirect_base", "/etc/netductor/secrets/REDIRECT_BASE"} {
		if b, err := os.ReadFile(p); err == nil {
			v := strings.TrimSpace(string(b))
			if v != "" {
				return strings.TrimRight(v, "/")
			}
		}
	}
	if b, err := os.ReadFile("/etc/netductor/secrets/domain"); err == nil {
		d := strings.TrimSpace(string(b))
		if d != "" {
			// prefer i.nd style if DOMAIN is nd.neyman.top
			return "https://redirect." + d
		}
	}
	return ""
}

func importRedirectURL(deep string) string {
	deep = strings.TrimSpace(deep)
	base := redirectBase()
	if deep == "" || base == "" {
		return ""
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		return ""
	}
	enc := base64.RawURLEncoding.EncodeToString([]byte(deep))
	return strings.TrimRight(base, "/") + "/r?u=" + enc
}

// showWorkProfileButton: SR Config Mac+OC profile is for the fleet operator account.
// Install used name "Pavel", not "operator".
func showWorkProfileButton(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "operator" || n == "pavel" {
		return true
	}
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("NETDUCTOR_WORK_PROFILE_USER"))); v != "" && n == v {
		return true
	}
	return false
}

func formatAccessRichHTML(name, mode, uri string) string {
	nl := "\n"
	title := "VLESS · secondary"
	switch mode {
	case "core":
		title = "VLESS · primary"
	case "sub":
		title = T("vpn_sub")
	}
	styleV, styleC, styleS := "", "", ""
	switch mode {
	case "core":
		styleC = ` style="primary"`
	case "sub":
		styleS = ` style="primary"`
	default:
		styleV = ` style="primary"`
	}
	var b strings.Builder
	b.WriteString("<h3>🔗 " + esc(title) + " · " + esc(name) + "</h3>" + nl)
	if uri != "" {
		b.WriteString(`<img src="tg://photo?id=qr1"/>` + nl)
		b.WriteString("<pre><code>" + esc(uri) + "</code></pre>" + nl)
		attr := func(s string) string {
			return strings.ReplaceAll(s, "&", "&amp;")
		}
		b.WriteString(`<tg-button-row align="left">`)
		if mode == "sub" {
			// Subscription: open HTTPS sub URL; clients refresh profiles from it.
			b.WriteString(`<tg-button type="url" url="` + attr(uri) + `">` + T("btn_open_sub") + `</tg-button>`)
			b.WriteString(`<tg-button type="callback_data" data="u:karing:` + name + `">Karing</tg-button>`)
			// rotate token
			b.WriteString(`<tg-button type="callback_data" data="u:subrot:` + name + `">` + T("btn_rotate") + `</tg-button>`)
		} else {
			enc := url.PathEscape(uri)
			sr := importRedirectURL("shadowrocket://add/" + enc)
			happ := importRedirectURL("happ://add/" + enc)
			incy := importRedirectURL("incy://add/" + enc)
			if sr != "" {
				b.WriteString(`<tg-button type="url" url="` + attr(sr) + `">Shadowrocket</tg-button>`)
			}
			if happ != "" {
				b.WriteString(`<tg-button type="url" url="` + attr(happ) + `">Happ</tg-button>`)
			}
			if incy != "" {
				b.WriteString(`<tg-button type="url" url="` + attr(incy) + `">INCY</tg-button>`)
			}
		}
		b.WriteString(`</tg-button-row>` + nl)
		if mode != "sub" && redirectBase() == "" {
			msg := `⚠️ <i>REDIRECT_BASE unset — set domain for Shadowrocket/Happ/INCY url buttons</i>`
			if getLang() != "en" {
				msg = `⚠️ <i>REDIRECT_BASE не задан — укажите домен для кнопок Shadowrocket/Happ/INCY</i>`
			}
			b.WriteString(`<p>` + msg + `</p>` + nl)
		}
		if mode == "sub" && uri == "" {
			msg := `⚠️ <i>Set REDIRECT_BASE or domain secret for subscription URL</i>`
			if getLang() != "en" {
				msg = `⚠️ <i>Задайте REDIRECT_BASE или domain для URL подписки</i>`
			}
			b.WriteString(`<p>` + msg + `</p>` + nl)
		}
	} else {
		b.WriteString("<p>❌ " + T("no_links") + "</p>" + nl)
	}
	b.WriteString(`<tg-button-row align="left">`)
	b.WriteString(`<tg-button type="callback_data"` + styleV + ` data="u:access:` + name + `:vless">VLESS</tg-button>`)
	b.WriteString(`<tg-button type="callback_data"` + styleS + ` data="u:access:` + name + `:sub">Sub</tg-button>`)
	b.WriteString(`<tg-button type="callback_data"` + styleC + ` data="u:access:` + name + `:core">` + T("mode_primary") + `</tg-button>`)
	if showWorkProfileButton(name) {
		b.WriteString(`<tg-button type="callback_data" data="u:workcfg:` + name + `">` + T("btn_sr_config") + `</tg-button>`)
	} else {
		b.WriteString(`<tg-button type="callback_data" data="u:workcfg:` + name + `:family">` + T("btn_sr_family") + `</tg-button>`)
	}
	b.WriteString(`<tg-button type="callback_data" data="u:karing:` + name + `">Karing</tg-button>`)
	b.WriteString(`</tg-button-row>`)
	return b.String()
}

func sendAppDeepLink(token string, chat int64, name, mode, client string) {
	uri := accessPayload(name, mode)
	if uri == "" {
		sendHTML(token, chat, "❌ "+T("no_links"), backKeyboard())
		return
	}
	enc := url.PathEscape(uri)
	var deep, label string
	switch client {
	case "happ":
		deep, label = "happ://add/"+enc, "Happ"
	case "incy":
		deep, label = "incy://add/"+enc, "INCY"
	default:
		deep, label = "shadowrocket://add/"+enc, "Shadowrocket"
	}
	// Prefer HTTP redirect button URL if redirect-serve is up
	if link := importRedirectURL(deep); link != "" {
		msg := "📲 <b>" + esc(label) + "</b>\n"
		msg += `<tg-button-row><tg-button type="url" url="` + strings.ReplaceAll(link, "&", "&amp;") + `">` + esc(label) + `</tg-button></tg-button-row>`
		sendHTML(token, chat, msg, backKeyboard())
		return
	}
	msg := "📲 <b>" + esc(label) + "</b>\n<pre><code>" + esc(deep) + "</code></pre>\n"
	msg += "<i>Скопируйте и откройте на телефоне.</i>"
	sendHTML(token, chat, msg, backKeyboard())
}

var accessShowMu sync.Mutex

// accessShareIDs tracks ephemeral QR+link messages per chat so navigation can delete them.
var accessShareIDs sync.Map // chatID → []int

func trackAccessShare(chat int64, ids ...int) {
	var out []int
	if v, ok := accessShareIDs.Load(chat); ok {
		out, _ = v.([]int)
	}
	for _, id := range ids {
		if id > 0 {
			out = append(out, id)
		}
	}
	accessShareIDs.Store(chat, out)
}

func clearAccessShare(token string, chat int64) {
	v, ok := accessShareIDs.LoadAndDelete(chat)
	if !ok {
		return
	}
	ids, _ := v.([]int)
	for _, id := range ids {
		_ = deleteMessage(token, chat, id)
	}
}

func showUserAccess(token string, chat int64, msgID int, name, mode string) {
	accessShowMu.Lock()
	defer accessShowMu.Unlock()
	if mode == "" {
		mode = "hub"
	}
	// Leaving a concrete share for hub/menu: drop previous QR+link messages.
	if mode == "hub" {
		clearAccessShare(token, chat)
		html := formatAccessHubHTML(name)
		kb := userAccessHubKeyboard(name)
		if msgID > 0 {
			reply(token, chat, msgID, html, kb)
		} else {
			sendHTML(token, chat, html, kb)
		}
		return
	}

	uri := accessPayload(name, mode)
	fmt.Fprintf(os.Stderr, "showUserAccess name=%s mode=%s uriLen=%d base=%q\n", name, mode, len(uri), redirectBase())
	if uri == "" && (mode == "sub" || mode == "singbox" || mode == "karingyaml") {
		fmt.Fprintln(os.Stderr, "accessPayload empty: redirectBase=", redirectBase(), "name=", name, "mode=", mode)
	}

	// Hub stays editable; share is a separate forwardable photo+caption message.
	hubHTML := formatAccessHubHTML(name)
	hubKB := userAccessHubKeyboard(name)
	if msgID > 0 {
		reply(token, chat, msgID, hubHTML, hubKB)
	}

	clearAccessShare(token, chat)
	if uri == "" {
		return
	}

	dir := filepath.Join("/etc/netductor/clients", name)
	_ = os.MkdirAll(dir, 0o700)
	qrPath := filepath.Join(dir, "qr-"+mode+".png")
	p := ensureQRFile(qrPath, uri)
	title := mode
	switch mode {
	case "vless":
		title = "VLESS"
	case "core":
		title = "Primary"
	case "sub":
		title = "Subscription"
	case "singbox", "sing-box", "sbjson":
		title = "sing-box JSON"
	case "karingyaml":
		title = "Karing YAML"
	}
	cap := "📱 <b>" + esc(title) + "</b> · <code>" + esc(name) + "</code>\n"
	cap += "<i>Forward this message to share QR + link.</i>\n\n"
	// Caption must stay under Telegram limits; full payload in monospace when short enough.
	if len(uri) <= 900 {
		cap += "<code>" + esc(uri) + "</code>"
	} else {
		cap += "<code>" + esc(uri[:400]) + "…</code>\n<i>full URL on Copy button if ≤256 chars</i>"
	}

	kbRows := [][]map[string]any{}
	if len(uri) <= 256 {
		kbRows = append(kbRows, []map[string]any{btnCopy("📋 Copy link", uri)})
	}
	if mode == "sub" || mode == "singbox" || mode == "sing-box" || mode == "sbjson" || mode == "karingyaml" || strings.HasPrefix(uri, "http") {
		kbRows = append(kbRows, []map[string]any{{"text": "🌐 Open URL", "url": uri}})
	}
	if mode == "singbox" || mode == "sing-box" || mode == "sbjson" {
		kbRows = append(kbRows, []map[string]any{btn("📄 Download JSON file", "u:access:"+name+":singboxfile", "primary")})
		if b := redirectBase(); b != "" {
			if tok, err := vpn.EnsureSubToken(name); err == nil && tok != "" {
				kbRows = append(kbRows, singBoxRemoteProfileCopyRows(name, b, tok)...)
			}
		}
	}
	kbRows = append(kbRows, []map[string]any{btn("✖️ Close share", "u:access:"+name+":hub", "")})
	shareKB := map[string]any{"inline_keyboard": kbRows}

	var shareIDs []int
	if p != "" {
		// Prefer classic photo (forward-friendly) over rich in-body media.
		if mid, err := sendPhotoHTML(token, chat, p, cap, shareKB); err == nil && mid > 0 {
			shareIDs = append(shareIDs, mid)
		} else if err != nil {
			fmt.Fprintln(os.Stderr, "sendPhotoHTML:", err)
			if mid, err2 := sendRichWithPhoto(token, chat, formatAccessRichHTML(name, mode, uri), p, "qr1", shareKB); err2 == nil {
				shareIDs = append(shareIDs, mid)
			} else {
				fmt.Fprintln(os.Stderr, "sendRichWithPhoto:", err2)
				mid := sendPlainHTML(token, chat, cap)
				if mid > 0 {
					shareIDs = append(shareIDs, mid)
				}
			}
		}
	} else {
		mid := sendPlainHTML(token, chat, cap)
		if mid > 0 {
			shareIDs = append(shareIDs, mid)
		}
	}
	trackAccessShare(chat, shareIDs...)
}

func formatAccessHubHTML(name string) string {
	nl := "\n"
	var b strings.Builder
	b.WriteString("<h3>🔗 " + T("user_access") + " · " + esc(name) + "</h3>" + nl)
	b.WriteString("<p><i>" + appTitle(
		"Pick a link type. QR + URL appear in a separate message you can forward. Switching type replaces that message.",
		"Выберите тип ссылки. QR и URL — отдельным сообщением (удобно переслать). Смена типа заменяет это сообщение.",
	) + "</i></p>" + nl)
	b.WriteString(`<tg-button-row align="left">`)
	b.WriteString(`<tg-button type="callback_data" data="u:access:` + name + `:vless">VLESS</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" data="u:access:` + name + `:sub">Sub</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" data="u:access:` + name + `:core">` + T("mode_primary") + `</tg-button>`)
	b.WriteString(`</tg-button-row>` + nl)
	b.WriteString(`<tg-button-row align="left">`)
	b.WriteString(`<tg-button type="callback_data" data="u:access:` + name + `:singbox">sing-box URL</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" data="u:access:` + name + `:singboxfile">📄 JSON file</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" data="u:access:` + name + `:karingyaml">Karing YAML</tg-button>`)
	b.WriteString(`</tg-button-row>` + nl)
	if showWorkProfileButton(name) {
		b.WriteString(`<tg-button-row align="left"><tg-button type="callback_data" data="u:workcfg:` + name + `">` + T("btn_sr_config") + `</tg-button></tg-button-row>`)
	}
	return b.String()
}

func userAccessHubKeyboard(name string) map[string]any {
	rows := [][]map[string]any{
		{btn("VLESS", "u:access:"+name+":vless", ""), btn("Sub", "u:access:"+name+":sub", "primary"), btn(T("mode_primary"), "u:access:"+name+":core", "")},
		{btn("sing-box URL", "u:access:"+name+":singbox", ""), btn("📄 JSON file", "u:access:"+name+":singboxfile", "primary")},
		{btn("Karing YAML", "u:access:"+name+":karingyaml", "")},
		{btn(T("user_card"), "u:open:"+name, ""), btn(T("users"), "m:users", "")},
		{btn(T("main_menu"), "m:menu", "primary")},
	}
	return map[string]any{"inline_keyboard": rows}
}

func showSRProfilePicker(token string, chat int64, msgID int, userName string) {
	nl := "\n"
	ru := getLang() != "en"
	var b strings.Builder
	b.WriteString(T("sr_picker_title") + nl)
	b.WriteString(T("sr_picker_hint") + nl + nl)
	for _, m := range vpn.SRProfiles() {
		if m.Operator && !showWorkProfileButton(userName) {
			continue
		}
		label, help := m.LabelEN, m.HelpEN
		if ru {
			label, help = m.LabelRU, m.HelpRU
		}
		// Card-style: title + help, then button row (Access hub pattern)
		b.WriteString("<b>" + esc(label) + "</b>" + nl)
		b.WriteString("<i>" + esc(help) + "</i>" + nl)
		b.WriteString(`<tg-button-row align="left"><tg-button type="callback_data" data="u:workcfg:` + userName + `:` + m.ID + `">📥 ` + esc(label) + `</tg-button></tg-button-row>` + nl + nl)
	}
	kb := userHubKeyboard(userName)
	if msgID > 0 {
		reply(token, chat, msgID, b.String(), kb)
	} else {
		sendHTML(token, chat, b.String(), kb)
	}
}

func sendSRProfileDocument(token string, chat int64, profile string) {
	profile = vpn.NormalizeSRProfile(profile)
	fname := "nd-sr-" + profile + ".conf"
	path := "/var/lib/netductor/profiles/" + fname
	if err := vpn.WriteShadowrocketRoutingFileProfile(path, profile); err != nil {
		path = "/tmp/" + fname
		if err2 := vpn.WriteShadowrocketRoutingFileProfile(path, profile); err2 != nil {
			sendHTML(token, chat, T("sr_gen_fail")+esc(err2.Error()), backKeyboard())
			return
		}
	}
	_ = vpn.WriteShadowrocketRoutingFileProfile("/etc/netductor/profiles/"+fname, profile)
	// keep legacy name for operator-mobile
	if profile == vpn.SRProfileOperatorMobile {
		_ = vpn.WriteShadowrocketRoutingFileProfile("/var/lib/netductor/profiles/nd-oc.conf", profile)
		_ = vpn.WriteShadowrocketRoutingFileProfile("/etc/netductor/profiles/nd-oc.conf", profile)
	}
	body, _ := os.ReadFile(path)
	cidrs := vpn.AdminNodeDirectCIDRs()
	nl := string([]byte{10})
	meta := vpn.SRProfileMeta{}
	for _, m := range vpn.SRProfiles() {
		if m.ID == profile {
			meta = m
			break
		}
	}
	label := meta.LabelEN
	help := meta.HelpEN
	if getLang() != "en" {
		if meta.LabelRU != "" {
			label = meta.LabelRU
		}
		if meta.HelpRU != "" {
			help = meta.HelpRU
		}
	}
	cap := "📥 <b>SR Config · " + esc(label) + "</b>" + nl
	cap += "<i>" + esc(help) + "</i>" + nl
	cap += T("sr_doc_hint") + nl
	if len(cidrs) == 0 {
		cap += T("sr_no_nodes") + nl
	} else {
		cap += "DIRECT nodes: <code>" + esc(strings.Join(cidrs, ", ")) + "</code>" + nl
	}
	if !strings.Contains(string(body), "FINAL,PROXY") {
		fmt.Fprintln(os.Stderr, "sendSRProfileDocument: unexpected body size=", len(body))
	}
	nav := backKeyboard()
	if err := sendDocumentFile(token, chat, path, cap, nav); err != nil {
		fmt.Fprintln(os.Stderr, "sendSRProfileDocument:", err)
		sendHTML(token, chat, T("sr_send_fail")+esc(err.Error()), nav)
		return
	}
	// Document may omit inline keys on some clients — follow-up nav message.
	sendHTML(token, chat, "📥 <b>SR Config</b> · "+esc(profile)+"\n<i>file above · use buttons below</i>", nav)
}

// showKaringProfilePicker lists Clash Meta profiles for Karing one-tap import.
func showKaringProfilePicker(token string, chat int64, msgID int, userName string) {
	nl := string([]byte{10})
	var b strings.Builder
	b.WriteString("<b>Karing</b> · " + esc(userName) + nl)
	if getLang() != "en" {
		b.WriteString("<i>Профили Clash Meta (как SR Config). Кнопка открывает Karing с импортом URL.</i>" + nl + nl)
	} else {
		b.WriteString("<i>Clash Meta profiles (same policy as SR Config). Button opens Karing with install-config URL.</i>" + nl + nl)
	}
	for _, m := range vpn.KaringProfiles() {
		if m.Operator && !showWorkProfileButton(userName) {
			continue
		}
		label, help := m.LabelEN, m.HelpEN
		if getLang() != "en" {
			if m.LabelRU != "" {
				label = m.LabelRU
			}
			if m.HelpRU != "" {
				help = m.HelpRU
			}
		}
		b.WriteString("<b>" + esc(label) + "</b>" + nl)
		b.WriteString("<i>" + esc(help) + "</i>" + nl)
		b.WriteString(`<tg-button-row align="left">`)
		b.WriteString(`<tg-button type="callback_data" data="u:karingcfg:` + userName + `:` + m.ID + `">📥 ` + esc(label) + `</tg-button>`)
		b.WriteString(`</tg-button-row>` + nl + nl)
	}
	b.WriteString(`<tg-button-row align="left">`)
	b.WriteString(`<tg-button type="callback_data" data="u:karingsc:` + userName + `">📱 iOS Shortcuts</tg-button>`)
	b.WriteString(`</tg-button-row>` + nl)
	kb := userHubKeyboard(userName)
	if msgID > 0 {
		reply(token, chat, msgID, b.String(), kb)
	} else {
		sendHTML(token, chat, b.String(), kb)
	}
}

// sendKaringImportLink builds public YAML URL + karing://install-config deep link.
func sendKaringImportLink(token string, chat int64, userName, profile string) {
	profile = vpn.NormalizeKaringProfile(profile)
	subTok, _ := vpn.EnsureSubToken(userName)
	if subTok == "" {
		sendHTML(token, chat, T("no_links"), backKeyboard())
		return
	}
	base := redirectBase()
	if base == "" {
		msg := `⚠️ <i>REDIRECT_BASE unset — cannot build Karing import URL</i>`
		if getLang() != "en" {
			msg = `⚠️ <i>REDIRECT_BASE не задан — нет URL для импорта Karing</i>`
		}
		sendHTML(token, chat, msg, backKeyboard())
		return
	}
	yamlURL := strings.TrimRight(base, "/") + "/sub/" + subTok + "/karing/" + profile + ".yaml"
	name := "nd-" + profile
	deep := "karing://install-config?url=" + url.QueryEscape(yamlURL) + "&name=" + url.QueryEscape(name)
	link := importRedirectURL(deep)
	if link == "" {
		link = deep
	}
	meta := vpn.SRProfileMeta{}
	for _, m := range vpn.KaringProfiles() {
		if m.ID == profile {
			meta = m
			break
		}
	}
	label := meta.LabelEN
	if getLang() != "en" && meta.LabelRU != "" {
		label = meta.LabelRU
	}
	nl := string([]byte{10})
	var b strings.Builder
	b.WriteString("📥 <b>Karing · " + esc(label) + "</b>" + nl)
	b.WriteString("<i>profile=" + esc(profile) + "</i>" + nl)
	if getLang() != "en" {
		b.WriteString("<i>Открой кнопку — Karing импортирует Clash Meta (ноды + правила как в SR).</i>" + nl)
	} else {
		b.WriteString("<i>Open button — Karing imports Clash Meta (nodes + rules like SR Config).</i>" + nl)
	}
	b.WriteString("<pre><code>" + esc(yamlURL) + "</code></pre>" + nl)
	b.WriteString(`<tg-button-row align="left">`)
	attr := func(s string) string { return strings.ReplaceAll(s, "&", "&amp;") }
	b.WriteString(`<tg-button type="url" url="` + attr(link) + `">Karing import</tg-button>`)
	b.WriteString(`<tg-button type="url" url="` + attr(yamlURL) + `">YAML</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" data="u:karingsc:` + userName + `">📱 Shortcuts</tg-button>`)
	b.WriteString(`</tg-button-row>` + nl)
	sendHTML(token, chat, b.String(), backKeyboard())
}

// sendKaringShortcutsGuide — iOS Shortcuts recipes for Wi‑Fi/LTE + karing:// (no native SSID in Karing).
func sendKaringShortcutsGuide(token string, chat int64, userName string) {
	subTok, _ := vpn.EnsureSubToken(userName)
	base := redirectBase()
	nl := string([]byte{10})
	var b strings.Builder
	b.WriteString("📱 <b>Karing · iOS Shortcuts</b>" + nl)
	if getLang() != "en" {
		b.WriteString("<i>Karing не умеет сам LTE/Wi‑Fi как SR. Обход: Shortcuts (iOS 18+) + scheme.</i>" + nl + nl)
		b.WriteString("<b>0. В Karing</b>" + nl)
		b.WriteString("Настройки → System Scheme Call → включи <code>karing://</code>" + nl + nl)
		b.WriteString("<b>1. Импорт профилей</b> (один раз)" + nl)
		b.WriteString("Кнопки ниже или Karing → профиль → <b>Karing import</b>." + nl + nl)
		b.WriteString("<b>2. Автоматизация Wi‑Fi</b>" + nl)
		b.WriteString("Команды → Автоматизация → + → <b>Wi‑Fi</b>" + nl)
		b.WriteString("• Домашний SSID → <b>подключён</b> → без спроса → Open URL → <code>karing://reconnect</code>" + nl)
		b.WriteString("• Тот же SSID → <b>отключён</b> (уход в LTE) → <code>karing://reconnect</code>" + nl + nl)
		b.WriteString("<b>3. Смена «режима» (опционально)</b>" + nl)
		b.WriteString("На Wi‑Fi: import <code>operator-mobile</code> + reconnect." + nl)
		b.WriteString("На LTE: import <code>operator-fullproxy</code> + reconnect." + nl)
		b.WriteString("(Scheme не умеет «выбрать профиль» — только install / connect / reconnect.)" + nl + nl)
		b.WriteString("<b>4. On Demand</b>" + nl)
		b.WriteString("Система → VPN → Karing → «По запросу» — держит туннель, профиль не меняет." + nl)
	} else {
		b.WriteString("<i>Karing has no built-in LTE/Wi‑Fi profile switch like SR. Use Shortcuts + karing://.</i>" + nl + nl)
		b.WriteString("<b>0. In Karing</b>" + nl)
		b.WriteString("Settings → System Scheme Call → enable <code>karing://</code>" + nl + nl)
		b.WriteString("<b>1. Import profiles once</b> via buttons below / Karing import." + nl + nl)
		b.WriteString("<b>2. Wi‑Fi automation</b>" + nl)
		b.WriteString("Shortcuts → Automation → + → <b>Wi‑Fi</b>" + nl)
		b.WriteString("• Home SSID → <b>Joined</b> → Don’t Ask → Open URL → <code>karing://reconnect</code>" + nl)
		b.WriteString("• Same SSID → <b>Left</b> (→ cellular) → <code>karing://reconnect</code>" + nl + nl)
		b.WriteString("<b>3. Optional profile swap</b>" + nl)
		b.WriteString("Wi‑Fi: install-config operator-mobile + reconnect; LTE: fullproxy + reconnect." + nl)
		b.WriteString("(No scheme to select an already-imported profile.)" + nl + nl)
		b.WriteString("<b>4. On Demand</b> — keeps VPN up; does not switch rule profile." + nl)
	}
	b.WriteString(nl + "<b>Scheme cheat-sheet</b>" + nl)
	b.WriteString("<code>karing://connect</code> · <code>disconnect</code> · <code>reconnect</code>" + nl)
	attr := func(s string) string { return strings.ReplaceAll(s, "&", "&amp;") }
	b.WriteString(`<tg-button-row align="left">`)
	if base != "" && subTok != "" {
		for _, prof := range []string{"operator-mobile", "operator-fullproxy", "family"} {
			yamlURL := strings.TrimRight(base, "/") + "/sub/" + subTok + "/karing/" + prof + ".yaml"
			deep := "karing://install-config?url=" + url.QueryEscape(yamlURL) + "&name=" + url.QueryEscape("nd-"+prof)
			link := importRedirectURL(deep)
			if link == "" {
				link = deep
			}
			label := "📥 " + prof
			b.WriteString(`<tg-button type="url" url="` + attr(link) + `">` + esc(label) + `</tg-button>`)
		}
	}
	rec := importRedirectURL("karing://reconnect")
	if rec == "" {
		rec = "karing://reconnect"
	}
	b.WriteString(`<tg-button type="url" url="` + attr(rec) + `">reconnect</tg-button>`)
	b.WriteString(`</tg-button-row>` + nl)
	if getLang() != "en" {
		b.WriteString(nl + "<b>.shortcut файлы</b> (ниже)" + nl)
		b.WriteString("iOS 15+ часто требует подпись. Если импорт отказал:" + nl)
		b.WriteString("• Настройки → Команды → разрешить недоверенные / Private Sharing" + nl)
		b.WriteString("• Или на Mac: <code>shortcuts sign --mode anyone -i file.shortcut -o signed.shortcut</code> (нужен iCloud)" + nl)
	} else {
		b.WriteString(nl + "<b>.shortcut files</b> (below)" + nl)
		b.WriteString("iOS 15+ often requires signing. If import fails:" + nl)
		b.WriteString("• Settings → Shortcuts → Allow Untrusted / Private Sharing" + nl)
		b.WriteString("• Or on Mac: <code>shortcuts sign --mode anyone -i file.shortcut -o signed.shortcut</code> (iCloud required)" + nl)
	}
	sendHTML(token, chat, b.String(), backKeyboard())

	// Attach generated .shortcut documents (Open URL only).
	dir := filepath.Join(os.TempDir(), "nd-shortcuts")
	_ = os.MkdirAll(dir, 0o700)
	sendOne := func(fname string, data []byte, cap string) {
		path := filepath.Join(dir, fname)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "shortcut write:", err)
			return
		}
		if err := sendDocumentFile(token, chat, path, cap, backKeyboard()); err != nil {
			fmt.Fprintln(os.Stderr, "shortcut send:", err)
		}
	}
	fn, data := vpn.BuildIOSShortcutKaringReconnect()
	sendOne(fn, data, "📎 nd-karing-reconnect.shortcut · Open URL karing://reconnect")
	if base != "" && subTok != "" {
		for _, prof := range []string{"operator-mobile", "operator-fullproxy", "family"} {
			yamlURL := strings.TrimRight(base, "/") + "/sub/" + subTok + "/karing/" + prof + ".yaml"
			fn, data := vpn.BuildIOSShortcutKaringImport(prof, yamlURL)
			sendOne(fn, data, "📎 "+fn+" · install-config "+prof)
		}
	}
}

// sendSingBoxClientDocument writes default JSON and a compact remote-profile picker (copy buttons, no URL spam).
func sendSingBoxClientDocument(token string, chat int64, name string) {
	body, err := vpn.SubscriptionSingBoxJSON(name)
	if err != nil {
		sendHTML(token, chat, "❌ sing-box JSON: "+esc(err.Error()), userAccessHubKeyboard(name))
		return
	}
	dir := filepath.Join("/tmp", "nd-sb-client")
	_ = os.MkdirAll(dir, 0o700)
	path := filepath.Join(dir, "nd-sing-box-"+name+".json")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		sendHTML(token, chat, "❌ write: "+esc(err.Error()), userAccessHubKeyboard(name))
		return
	}
	cap := "📄 <b>sing-box client</b> · <code>" + esc(name) + "</code>\n"
	cap += "<i>Import as local profile in SFI/SFM / pure sing-box (1.13+).</i>"
	if err := sendDocumentFile(token, chat, path, cap, userAccessHubKeyboard(name)); err != nil {
		fmt.Fprintln(os.Stderr, "sendSingBoxClientDocument:", err)
		sendHTML(token, chat, "❌ send document: "+esc(err.Error()), userAccessHubKeyboard(name))
	}
	sendSingBoxRemoteProfilesPicker(token, chat, name)
}

// sendSingBoxRemoteProfilesPicker: short labels + 📋 copy_text (URL not printed).
func sendSingBoxRemoteProfilesPicker(token string, chat int64, name string) {
	base := redirectBase()
	tok, err := vpn.EnsureSubToken(name)
	if base == "" || err != nil || tok == "" {
		return
	}
	rows := singBoxRemoteProfileCopyRows(name, base, tok)
	if len(rows) == 0 {
		return
	}
	rows = append(rows, []map[string]any{btn("✖️ Close", "u:access:"+name+":hub", "")})
	kb := map[string]any{"inline_keyboard": rows}
	html := "🔗 <b>Remote profiles</b> · <code>" + esc(name) + "</code>\n"
	html += "<i>SFM → Dashboard → Remote · tap 📋 to copy URL (not shown here).</i>"
	sendHTML(token, chat, html, kb)
}

func singBoxRemoteProfileURL(base, tok, profileID string) string {
	return strings.TrimRight(base, "/") + "/sub/" + tok + "/sing-box/" + profileID + ".json"
}

func singBoxProfileCopyLabel(meta vpn.ClientProfileMeta) string {
	ru := getLang() != "en"
	label := meta.LabelEN
	if ru && meta.LabelRU != "" {
		label = meta.LabelRU
	}
	// keep button text short for 2-per-row layout
	if len(label) > 28 {
		label = label[:27] + "…"
	}
	return "📋 " + label
}

// sendSingBoxProfileURLOnce posts a single remote URL (long-press to copy) when copy_text limit is exceeded.
func sendSingBoxProfileURLOnce(token string, chat int64, name, profileID string) {
	profileID = vpn.NormalizeClientProfile(profileID)
	if !vpn.ClientProfileAllowedForUser(name, profileID) {
		sendHTML(token, chat, "❌ profile not allowed", userAccessHubKeyboard(name))
		return
	}
	base := redirectBase()
	tok, err := vpn.EnsureSubToken(name)
	if base == "" || err != nil || tok == "" {
		sendHTML(token, chat, "❌ redirect base / token unavailable", userAccessHubKeyboard(name))
		return
	}
	u := singBoxRemoteProfileURL(base, tok, profileID)
	sendHTML(token, chat, "🔗 <code>"+esc(profileID)+"</code>\n<code>"+esc(u)+"</code>", userAccessHubKeyboard(name))
}

func singBoxRemoteProfileCopyRows(name, base, tok string) [][]map[string]any {
	var rows [][]map[string]any
	var row []map[string]any
	for _, meta := range vpn.ClientProfiles() {
		if !vpn.ClientProfileAllowedForUser(name, meta.ID) {
			continue
		}
		u := singBoxRemoteProfileURL(base, tok, meta.ID)
		label := singBoxProfileCopyLabel(meta)
		var cell map[string]any
		if len(u) <= 256 {
			cell = btnCopy(label, u)
		} else {
			// Telegram copy_text limit — fall back to callback that posts the URL once.
			cell = btn(label, "u:access:"+name+":sbcopy:"+meta.ID, "")
		}
		row = append(row, cell)
		if len(row) >= 2 {
			rows = append(rows, row)
			row = nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	return rows
}
