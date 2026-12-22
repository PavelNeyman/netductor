package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
	"sync/atomic"

	"github.com/PavelNeyman/netductor/internal/edge"
	"github.com/PavelNeyman/netductor/internal/integrity"
	"github.com/PavelNeyman/netductor/internal/notify"
	"github.com/PavelNeyman/netductor/internal/sbpin"
	ndver "github.com/PavelNeyman/netductor/internal/version"
)

var primarySingBoxInstallBusy atomic.Bool

func formatRelayListHTML() string {
	_ = runND("secondary", "status")
	ex := strings.TrimSpace(runND("secondary", "exit", "status"))
	nl := string([]byte{10})
	body := formatNodesListHTML()
	head := "📡 <b>Nodes / secondary</b>" + nl + "RU exit (Via Primary): <code>" + esc(ex) + "</code>"
	if getLang() != "en" {
		head = "📡 <b>Nodes / secondary</b>" + nl + "RU-выход (Через Primary): <code>" + esc(ex) + "</code>"
	}
	return head + nl + nl + body + nl + formatRelayActionsHTML()
}

// nodeCard is the single view-model for TG node screens (primary, secondary, edge).
type nodeCard struct {
	ID       string
	Host     string
	Role     string
	IP       string
	Status   string
	Version  string
	CPU      float64
	MemUsed  int64
	MemTotal int64
	Load     float64
	Lines    []string // optional extra lines (already HTML)
}

func nodeRole(id string) string {
	for _, l := range strings.Split(runND("nodes", "list"), "\n") {
		if !strings.Contains(l, "id="+id) {
			continue
		}
		for _, p := range strings.Split(l, "\t") {
			if strings.HasPrefix(p, "role=") {
				return strings.TrimPrefix(p, "role=")
			}
		}
	}
	return ""
}

func parseNodeFields(line string) map[string]string {
	m := map[string]string{}
	for _, p := range strings.Split(line, "\t") {
		if i := strings.IndexByte(p, '='); i > 0 {
			m[p[:i]] = p[i+1:]
		}
	}
	return m
}

func sampleHostMetrics() (cpu float64, memUsed, memTotal int64, load1 float64) {
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		fmt.Sscanf(string(b), "%f", &load1)
	}
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		var total, avail int64
		for _, line := range strings.Split(string(b), string([]byte{10})) {
			if strings.HasPrefix(line, "MemTotal:") {
				fmt.Sscanf(line, "MemTotal: %d", &total)
			}
			if strings.HasPrefix(line, "MemAvailable:") {
				fmt.Sscanf(line, "MemAvailable: %d", &avail)
			}
		}
		memTotal = total / 1024
		if total > 0 {
			memUsed = (total - avail) / 1024
		}
	}
	cpu = load1 * 50
	if cpu > 100 {
		cpu = 100
	}
	return
}

func formatNodeCardHTML(c nodeCard) string {
	nl := string([]byte{10})
	host := c.Host
	if host == "" {
		host = c.ID
	}
	role := c.Role
	if role == "" {
		role = "—"
	}
	st := c.Status
	if st == "" {
		st = "—"
	}
	idShort := c.ID
	if len(idShort) > 18 {
		idShort = idShort[:8] + "…" + idShort[len(idShort)-6:]
	}
	var b strings.Builder
	b.WriteString("🖥 <b>" + esc(host) + "</b>" + nl)
	if getLang() != "en" {
		b.WriteString("<i>📊 метрики · 📜 journal · ♻️ restart · 📦 pin sing-box · ⬆ upgrade · 🔁 reboot</i>" + nl)
	} else {
		b.WriteString("<i>📊 metrics · 📜 journal · ♻️ restart · 📦 pin sing-box · ⬆ upgrade · 🔁 reboot</i>" + nl)
	}
	b.WriteString("<table bordered striped compact>" + nl)
	b.WriteString("<tr><th>" + T("th_field") + "</th><th>" + T("th_value") + "</th></tr>" + nl)
	b.WriteString("<tr><td>role</td><td>" + esc(displayRole(role)) + "</td></tr>" + nl)
	b.WriteString("<tr><td>id</td><td>" + esc(idShort) + "</td></tr>" + nl)
	if c.IP != "" {
		b.WriteString("<tr><td>ip</td><td>" + esc(c.IP) + "</td></tr>" + nl)
	}
	b.WriteString("<tr><td>status</td><td>" + esc(st) + "</td></tr>" + nl)
	ver := c.Version
	if ver == "" {
		ver = "—"
	}
	b.WriteString("<tr><td>version</td><td><code>" + esc(ver) + "</code></td></tr>" + nl)
	b.WriteString("</table>" + nl + nl)
	b.WriteString("<table bordered striped>" + nl)
	b.WriteString("<tr><th>metric</th><th>value</th></tr>" + nl)
	b.WriteString(fmt.Sprintf("<tr><td>cpu</td><td>%.1f%%</td></tr>"+nl, c.CPU))
	b.WriteString(fmt.Sprintf("<tr><td>mem</td><td>%d / %d MB</td></tr>"+nl, c.MemUsed, c.MemTotal))
	b.WriteString(fmt.Sprintf("<tr><td>load</td><td>%.2f</td></tr>"+nl, c.Load))
	b.WriteString("</table>")
	if len(c.Lines) > 0 {
		b.WriteString(nl + nl)
		for _, line := range c.Lines {
			b.WriteString(line + nl)
		}
	}
	// Node actions in body; navigation under message (nodeCardKeyboard)
	id := c.ID
	b.WriteString(nl + nl)
	b.WriteString(`<tg-button-row align="left">`)
	b.WriteString(`<tg-button type="callback_data" style="link" data="m:nd:m:` + id + `">📊</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" style="link" data="m:nd:j:` + id + `">📜</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" style="link" data="m:nd:s:` + id + `">♻️</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" style="primary" data="m:nd:sb:` + id + `">📦</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" style="link" data="m:nd:u:` + id + `">⬆</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" style="danger" data="m:nd:r:` + id + `">🔁</tg-button>`)
	b.WriteString(`</tg-button-row>`)
	return strings.TrimRight(b.String(), nl)
}

func loadNodeCard(id string) nodeCard {
	c := nodeCard{ID: id}
	for _, l := range strings.Split(runND("nodes", "list"), "\n") {
		if !strings.Contains(l, "id="+id) {
			continue
		}
		f := parseNodeFields(l)
		c.Host = f["host"]
		c.Role = f["role"]
		c.IP = f["ip"]
		c.Status = f["status"]
		break
	}
	if c.Role == "" {
		c.Role = nodeRole(id)
	}
	isRelay := displayRole(c.Role) == "egress" || strings.HasPrefix(id, "secondary-") || strings.HasPrefix(id, "relay-")
	if isRelay {
		detail := runND("secondary", "device", id)
		sbOK, sbVer := "", ""
		for _, dl := range strings.Split(detail, "\n") {
			dl = strings.TrimSpace(dl)
			if strings.HasPrefix(dl, "status:") {
				c.Status = strings.TrimSpace(strings.TrimPrefix(dl, "status:"))
			}
			if strings.HasPrefix(dl, "version:") {
				c.Version = strings.TrimSpace(strings.TrimPrefix(dl, "version:"))
			}
			// Machine line: sb_ok=true sb_ver=1.14.9 cpu=… mem_used=… mem_total=… load=…
			// Legacy: sb= true cpu= … mem= … / … load= …
			if strings.HasPrefix(dl, "sb_ok=") || strings.HasPrefix(dl, "sb=") {
				for _, tok := range strings.Fields(dl) {
					kv := strings.SplitN(tok, "=", 2)
					if len(kv) != 2 {
						continue
					}
					k, v := kv[0], kv[1]
					switch k {
					case "sb_ok", "sb":
						sbOK = v
					case "sb_ver":
						sbVer = v
					case "cpu":
						_, _ = fmt.Sscanf(v, "%f", &c.CPU)
					case "mem_used", "mem":
						_, _ = fmt.Sscanf(v, "%d", &c.MemUsed)
					case "mem_total":
						_, _ = fmt.Sscanf(v, "%d", &c.MemTotal)
					case "load":
						_, _ = fmt.Sscanf(v, "%f", &c.Load)
					}
				}
				// legacy "mem= 100 / 200" tokens without keys after Fields
				if c.MemTotal == 0 && strings.Contains(dl, " / ") {
					fields := strings.Fields(dl)
					for i, f := range fields {
						if f == "/" && i+1 < len(fields) {
							_, _ = fmt.Sscanf(fields[i+1], "%d", &c.MemTotal)
						}
					}
				}
			}
			if strings.HasPrefix(dl, "pending:") {
				c.Lines = append(c.Lines, "⏳ <code>"+esc(dl)+"</code>")
			}
			if strings.HasPrefix(dl, "last_cmd:") {
				c.Lines = append(c.Lines, "✅ <code>"+esc(dl)+"</code>")
			}
		}
		if c.Status == "" {
			c.Status = "online"
		}
		// sing-box / agent plane (from heartbeat singbox_ok)
		stSB := "🔴 unknown"
		switch strings.ToLower(sbOK) {
		case "true", "1", "active":
			stSB = "🟢 active"
		case "false", "0":
			stSB = "🔴 inactive"
		}
		if sbVer != "" {
			stSB = stSB + " · " + sbVer
		}
		c.Lines = append(c.Lines,
			"<table bordered striped>",
			"<tr><th>service</th><th>state</th></tr>",
			"<tr><td>sing-box</td><td>"+esc(stSB)+"</td></tr>",
			"</table>",
		)
		return c
	}
	for _, d := range edge.ListDevices() {
		if d.DeviceID != id {
			continue
		}
		if d.Agent != "" {
			c.Version = d.Agent
		}
		if d.Healthy {
			c.Status = "online"
		} else if c.Status == "" {
			c.Status = "offline"
		}
		if c.Host == "" && d.Hostname != "" {
			c.Host = d.Hostname
		}
		if c.IP == "" && d.WANIP != "" {
			c.IP = d.WANIP
		}
		return c
	}
	c.CPU, c.MemUsed, c.MemTotal, c.Load = sampleHostMetrics()
	if c.Version == "" {
		c.Version = ndver.Release
	}
	if c.Status == "" {
		c.Status = "online"
	}
	var sb strings.Builder
	sb.WriteString("<table bordered striped>" + string([]byte{10}))
	sb.WriteString("<tr><th>service</th><th>state</th></tr>" + string([]byte{10}))
	for _, u := range []string{"sing-box", "netductor-api", "netductor-telegram-bot"} {
		out, _ := exec.Command("systemctl", "is-active", u).CombinedOutput()
		st := strings.TrimSpace(string(out))
		if st == "active" {
			st = "🟢 active"
		} else {
			st = "🔴 " + st
		}
		if u == "sing-box" {
			if vout, err := exec.Command("sing-box", "version").CombinedOutput(); err == nil {
				if ver := extractPrimarySingBoxVer(string(vout)); ver != "" {
					st = st + " · " + ver
				}
			}
		}
		sb.WriteString("<tr><td>" + esc(u) + "</td><td>" + esc(st) + "</td></tr>" + string([]byte{10}))
	}
	sb.WriteString("</table>")
	c.Lines = append(c.Lines, sb.String())
	if lb, err := os.ReadFile("/var/lib/netductor/core-upgrade.log"); err == nil {
		s := strings.TrimSpace(string(lb))
		if s != "" && s != "started" {
			if len(s) > 350 {
				s = s[len(s)-350:]
			}
			c.Lines = append(c.Lines, "📋 <b>last upgrade</b>", "<pre>"+esc(s)+"</pre>")
		}
	}
	return c
}

func formatNodeDetailHTML(id string) string {
	return formatNodeCardHTML(loadNodeCard(id))
}

func formatCmdQueuedHTML(kind, nodeID, raw string) string {
	nl := string([]byte{10})
	c := loadNodeCard(nodeID)
	host := c.Host
	if host == "" {
		host = nodeID
	}
	title := "🔄 <b>Upgrade</b>"
	if kind == "reboot" {
		title = "♻️ <b>Reboot</b>"
	}
	var b strings.Builder
	b.WriteString(title + nl + nl)
	b.WriteString("<table bordered striped>" + nl)
	b.WriteString("<tr><th>" + T("th_field") + "</th><th>" + T("th_value") + "</th></tr>" + nl)
	b.WriteString("<tr><td>node</td><td>" + esc(host) + "</td></tr>" + nl)
	b.WriteString("<tr><td>role</td><td>" + esc(displayRole(c.Role)) + "</td></tr>" + nl)
	b.WriteString("<tr><td>status</td><td>queued</td></tr>" + nl)
	b.WriteString("</table>" + nl)
	b.WriteString("<i>" + T("cmd_wait_hint") + "</i>")
	b.WriteString(formatRelayActionsHTML())
	return b.String()
}

func enqueueNodeCmd(id, cmd string) string {
	role := nodeRole(id)
	isRelay := role == "secondary" || role == "egress" || strings.HasPrefix(id, "secondary-")
	if !isRelay {
		return runND("nodes", "local-cmd", cmd)
	}
	out := runND("secondary", "cmd", id, cmd)
	low := strings.ToLower(out)
	if strings.Contains(low, "does not exist") || strings.Contains(low, "not found") || strings.Contains(low, "exit status") {
		return runND("nodes", "local-cmd", cmd)
	}
	return out
}

func formatJournalHTML(id string) string {
	nl := string([]byte{10})
	role := nodeRole(id)
	var out string
	if role == "secondary" || role == "egress" || strings.HasPrefix(id, "secondary-") {
		out = runND("secondary", "cmd", id, "metrics") // soft; journal via secondary agent later
		out = "secondary journal: use Metrics / last_cmd for now\n" + out
	} else {
		b, _ := exec.Command("journalctl", "-u", "sing-box", "-n", "40", "--no-pager", "-o", "short-iso").CombinedOutput()
		out = string(b)
	}
	if len(out) > 3500 {
		out = out[len(out)-3500:]
	}
	return "📋 <b>Journal</b>" + nl + "<pre>" + esc(out) + "</pre>"
}

func restartSingBox(id string) string {
	role := nodeRole(id)
	if role == "secondary" || role == "egress" || strings.HasPrefix(id, "secondary-") {
		return runND("secondary", "cmd", id, "restart:sing-box")
	}
	b, err := exec.Command("systemctl", "restart", "sing-box").CombinedOutput()
	if err != nil {
		return string(b) + "\n" + err.Error()
	}
	return "ok\n" + string(b)
}

func installSingBoxPin(id string) string {
	role := nodeRole(id)
	if role == "secondary" || role == "egress" || strings.HasPrefix(id, "secondary-") {
		out := runND("secondary", "cmd", id, "install:singbox")
		var b strings.Builder
		b.WriteString("queued install:singbox (binary-only pin)\n")
		b.WriteString(out)
		b.WriteString("\n\nAsync: final TG alert only when install finishes (journal + TTL).\n")
		b.WriteString("Also: netductor secondary status → last_cmd\n")
		return b.String()
	}
	// Deliver any finished primary journal left after bot restart / failed notify.
	deliverPrimarySingBoxJournal()
	if !primarySingBoxInstallBusy.Load() {
		sbpin.ExpireRunning()
	}
	if _, ok := sbpin.PeekFinished(); ok {
		deliverPrimarySingBoxJournal()
		return "previous install result was pending — check TG alerts; retry after delivery"
	}
	if sbpin.IsRunning() {
		return "install already running on primary — wait for TG alert"
	}
	if !primarySingBoxInstallBusy.CompareAndSwap(false, true) {
		return "install already running on primary — wait for TG alert"
	}
	if err := sbpin.MarkRunning("primary started"); err != nil {
		primarySingBoxInstallBusy.Store(false)
		if err == sbpin.ErrPendingDelivery {
			deliverPrimarySingBoxJournal()
			return err.Error()
		}
		return "journal: " + err.Error()
	}
	go func() {
		defer primarySingBoxInstallBusy.Store(false)
		out := runPrimarySingBoxPinInstall()
		ok := strings.Contains(out, "result=ok")
		_ = sbpin.MarkDone(ok, out)
		deliverPrimarySingBoxJournal()
	}()
	return "started on primary (background)\nTG alert when finished (journal survives bot restart; 20m TTL)."
}

func deliverPrimarySingBoxJournal() {
	st, ok := sbpin.PeekFinished()
	if !ok {
		return
	}
	out := st.Log
	if len(out) > 3000 {
		out = out[len(out)-3000:]
	}
	mark := "❌"
	if st.OK {
		mark = "✅"
	}
	if err := notify.Telegram(mark + " <b>Primary sing-box pin</b>\n<pre>" + tgEscapePre(out) + "</pre>"); err == nil {
		sbpin.AckFinished(st)
	}
}


func runPrimarySingBoxPinInstall() string {
	const bin = "/usr/local/bin/sing-box"
	const prev = "/usr/local/bin/sing-box.prev"
	const cfg = "/usr/local/etc/sing-box/config.json"
	var b strings.Builder

	beforeVer := ""
	if out, err := exec.Command(bin, "version").CombinedOutput(); err == nil {
		beforeVer = extractPrimarySingBoxVer(string(out))
		b.WriteString("before=" + beforeVer + "\n")
	}

	if st, err := os.Stat(bin); err == nil && st.Mode().IsRegular() {
		if data, err := os.ReadFile(bin); err == nil && len(data) > 0 {
			_ = os.WriteFile(prev, data, 0o755)
			b.WriteString("prev binary saved\n")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "netductor", "install", "singbox-bin").CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		b.Write(out)
		b.WriteString("\ninstall error: timeout (18m)\n")
		b.WriteString("result=fail\n")
		return b.String()
	}
	b.Write(out)
	if err != nil {
		b.WriteString("\ninstall error: " + err.Error())
		b.WriteString("result=fail\n")
		return b.String()
	}
	if _, err := os.Stat(bin + ".prev"); err == nil {
		_ = os.Rename(bin+".prev", prev)
	}

	afterVer := ""
	if aout, aerr := exec.Command(bin, "version").CombinedOutput(); aerr == nil {
		afterVer = extractPrimarySingBoxVer(string(aout))
	}
	skipped := strings.Contains(string(out), "already at pin") || strings.Contains(string(out), "skip download")
	unchanged := beforeVer != "" && beforeVer == afterVer

	check, cerr := exec.Command(bin, "check", "-c", cfg).CombinedOutput()
	b.WriteString("\n--- check ---\n")
	b.Write(check)
	if cerr != nil {
		b.WriteString("\ncheck failed — restoring prev if present\n")
		if pb, err := os.ReadFile(prev); err == nil && len(pb) > 0 {
			_ = os.WriteFile(bin, pb, 0o755)
			b.WriteString("restored prev (no restart of bad binary)\n")
		}
		b.WriteString("result=fail\n")
		return b.String()
	}

	if skipped || unchanged {
		b.WriteString("\nalready at pin — skip restart\n")
		b.WriteString("after=" + afterVer + "\n")
		active, _ := exec.Command("systemctl", "is-active", "sing-box").CombinedOutput()
		b.WriteString("active=" + strings.TrimSpace(string(active)) + "\n")
		if strings.TrimSpace(string(active)) == "active" {
			acceptIntegrityAfterPin(&b)
			b.WriteString("result=ok\n")
		} else {
			b.WriteString("result=fail\n")
		}
		return b.String()
	}

	rest, rerr := exec.Command("systemctl", "restart", "sing-box").CombinedOutput()
	b.WriteString("\n--- restart ---\n")
	b.Write(rest)
	if rerr != nil {
		b.WriteString("\nrestart error: " + rerr.Error())
		if pb, err := os.ReadFile(prev); err == nil && len(pb) > 0 {
			_ = os.WriteFile(bin, pb, 0o755)
			_, _ = exec.Command("systemctl", "restart", "sing-box").CombinedOutput()
			b.WriteString("\nrestored prev after failed restart\n")
		}
		return b.String()
	}
	ver, _ := exec.Command(bin, "version").CombinedOutput()
	b.WriteString("\n--- version ---\n")
	b.Write(ver)
	active, _ := exec.Command("systemctl", "is-active", "sing-box").CombinedOutput()
	b.WriteString("active=" + strings.TrimSpace(string(active)) + "\n")
	if strings.TrimSpace(string(active)) == "active" {
		acceptIntegrityAfterPin(&b)
	}
	return b.String()
}

func extractPrimarySingBoxVer(versionOutput string) string {
	for _, line := range strings.Split(versionOutput, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		for i, f := range fields {
			if strings.EqualFold(f, "version") && i+1 < len(fields) {
				return strings.TrimPrefix(fields[i+1], "v")
			}
		}
	}
	return ""
}

// acceptIntegrityAfterPin refreshes file hash manifest after intentional sing-box pin.
func acceptIntegrityAfterPin(log *strings.Builder) {
	// Only sing-box hash — other component drifts stay visible until explicit accept.
	if err := integrity.UpdateFileHashes([]string{"/usr/local/bin/sing-box"}); err != nil {
		if log != nil {
			log.WriteString("integrity sing-box hash: " + err.Error() + "\n")
		}
		return
	}
	if log != nil {
		log.WriteString("integrity sing-box hash updated\n")
	}
}


func tgEscapePre(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}


func formatInstallSingBoxConfirmHTML(id string) string {
	nl := string([]byte{10})
	c := loadNodeCard(id)
	host := c.Host
	if host == "" {
		host = id
	}
	var b strings.Builder
	b.WriteString("📦 <b>Install sing-box pin</b>" + nl + nl)
	b.WriteString("node: <code>" + esc(host) + "</code>" + nl)
	b.WriteString("id: <code>" + esc(id) + "</code>" + nl)
	b.WriteString("pin: <code>sing-box (binary-only)</code>" + nl + nl)
	if getLang() != "en" {
		b.WriteString("Скачает <b>закреплённую</b> версию sing-box, сделает <code>check</code>, затем restart." + nl)
		b.WriteString("При ошибке check на secondary откатит предыдущий бинарь." + nl + nl)
		b.WriteString("Продолжить?")
	} else {
		b.WriteString("Downloads the <b>pinned</b> sing-box build, runs <code>check</code>, then restart." + nl)
		b.WriteString("On secondary, failed check restores the previous binary." + nl + nl)
		b.WriteString("Continue?")
	}
	return b.String()
}

func installSingBoxConfirmKeyboard(id string) map[string]any {
	yes := "Yes"
	no := "Cancel"
	if getLang() != "en" {
		yes, no = "Да", "Отмена"
	}
	return map[string]any{"inline_keyboard": [][]map[string]any{
		{btn("✅ "+yes, "m:nd:sbok:"+id, "primary"), btn("❌ "+no, "m:nd:o:"+id, "")},
	}}
}
