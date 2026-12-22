package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/PavelNeyman/netductor/internal/fleet"
	"github.com/PavelNeyman/netductor/internal/migrate"
	"github.com/PavelNeyman/netductor/internal/secondary"
	"github.com/PavelNeyman/netductor/internal/stack"
	ndupdate "github.com/PavelNeyman/netductor/internal/update"
	ndver "github.com/PavelNeyman/netductor/internal/version"
)

func formatVersionsHTML(force bool) string {
	ru := getLang() != "en"
	nl := string([]byte{10})
	d := fleet.Build()
	st := stack.Collect()
	var b strings.Builder
	if ru {
		b.WriteString("🔄 <b>Версии</b>" + nl)
		b.WriteString("<i>легенда: 🟢 актуально · 🆕 новее</i>" + nl + nl)
	} else {
		b.WriteString("🔄 <b>Versions</b>" + nl)
		b.WriteString("<i>legend: 🟢 current · 🆕 newer</i>" + nl + nl)
	}

	latest := ""
	if force {
		if t, err := ndupdate.LatestReleaseTagForce(); err == nil {
			latest = t
		}
	} else {
		latest = d.LatestRelease
		if latest == "" {
			if t, err := ndupdate.LatestReleaseTag(); err == nil {
				latest = t
			}
		}
	}

	b.WriteString("<table bordered striped compact>" + nl)
	b.WriteString("<tr><th>#</th><th>node</th><th>now</th><th>latest</th></tr>" + nl)
	local := d.PrimaryVersion
	if local == "" {
		local = ndver.Running()
	}
	stIcon := "🟢"
	if latest != "" && ndupdate.Newer(latest, local) {
		stIcon = "🆕"
	}
	b.WriteString(fmt.Sprintf("<tr><td>1</td><td>primary</td><td><code>%s</code> %s</td><td><code>%s</code></td></tr>"+nl,
		esc(local), stIcon, esc(orDash(latest))))

	secVer := "—"
	secOnline := false
	for _, n := range d.Secondaries {
		if n.Version != "" {
			secVer = n.Version
		}
		if n.Online {
			secOnline = true
		}
	}
	if secVer == "—" {
		for _, dev := range secondary.List() {
			if dev.Version != "" {
				secVer = dev.Version
			}
			if secondary.Online(dev, 2*time.Minute) {
				secOnline = true
			}
		}
	}
	st2 := "🟢"
	if latest != "" && secVer != "—" && ndupdate.Newer(latest, secVer) {
		st2 = "🆕"
	}
	if !secOnline && secVer != "—" {
		st2 = "🔴"
	}
	b.WriteString(fmt.Sprintf("<tr><td>2</td><td>secondary</td><td><code>%s</code> %s</td><td><code>%s</code></td></tr>"+nl,
		esc(secVer), st2, esc(orDash(latest))))
	b.WriteString("</table>" + nl + nl)

	// stack summary one line
	b.WriteString("<table bordered striped compact>" + nl)
	if ru {
		b.WriteString("<tr><th>стек</th><th>значение</th></tr>" + nl)
	} else {
		b.WriteString("<tr><th>stack</th><th>value</th></tr>" + nl)
	}
	b.WriteString(fmt.Sprintf("<tr><td>release</td><td><code>%s</code></td></tr>"+nl, esc(st.Release)))
	b.WriteString(fmt.Sprintf("<tr><td>prev</td><td><code>%s</code></td></tr>"+nl, esc(orDash(st.Prev))))
	tok := ndupdate.GetTokenStatus()
	tokS := "❌"
	if tok.Configured {
		tokS = "✅"
	}
	b.WriteString(fmt.Sprintf("<tr><td>github token</td><td>%s</td></tr>"+nl, tokS))
	b.WriteString("</table>" + nl + nl)
	if !migrate.NeedsOperatorAttention() {
		b.WriteString("🧩 Startup migrations: <b>ok</b>" + nl + nl)
	}
	b.WriteString(formatUpdateJobsSnippet(ru, nl))
	b.WriteString("<i>" + T("ver_apply_hint") + "</i>" + nl)

	// Scope on the versions screen itself (not only after a second Apply confirm).
	applyTag := strings.TrimSpace(latest)
	if applyTag == "" {
		applyTag = "v" + strings.TrimPrefix(strings.TrimSpace(st.Release), "v")
	}
	if applyTag != "" && !strings.HasPrefix(applyTag, "v") {
		applyTag = "v" + applyTag
	}
	b.WriteString(`<tg-button-row align="left">`)
	b.WriteString(`<tg-button type="callback_data" style="primary" data="m:ver:apply:go:` + applyTag + `">⬇️ Fleet</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" data="m:ver:apply:ctl:` + applyTag + `">Control</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" data="m:ver:apply:eg:` + applyTag + `">Egress</tg-button>`)
	b.WriteString(`</tg-button-row>`)
	// Optional confirm entry still available if tag must be refreshed first.
	b.WriteString(`<tg-button-row align="left">`)
	b.WriteString(`<tg-button type="callback_data" data="m:ver:apply">⬇️ Apply…</tg-button>`)
	b.WriteString(`</tg-button-row>`)
	b.WriteString(`<tg-button-row align="left">`)
	if ru {
		b.WriteString(`<tg-button type="callback_data" data="m:ver:refresh">🔄 обновить с GitHub</tg-button>`)
	} else {
		b.WriteString(`<tg-button type="callback_data" data="m:ver:refresh">🔄 refresh GitHub</tg-button>`)
	}
	b.WriteString(`<tg-button type="callback_data" data="m:stack">🧱 Stack</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" data="m:stack:rollback">↩️ Rollback</tg-button>`)
	b.WriteString(`<tg-button type="callback_data" data="m:ver:jobs">📋 jobs</tg-button>`)
	b.WriteString(`</tg-button-row>`)
	return b.String()
}

func formatUpdateJobsSnippet(ru bool, nl string) string {
	var b strings.Builder
	b.WriteString("<b>" + T("ver_jobs") + "</b>" + nl)
	b.WriteString("<table bordered striped compact>" + nl)
	b.WriteString("<tr><th>comp</th><th>state</th><th>target</th><th>err</th></tr>" + nl)
	anyJ := false
	for _, c := range []ndupdate.ComponentID{ndupdate.ComponentNode, ndupdate.ComponentTG, ndupdate.ComponentAgent} {
		j, ok := ndupdate.DefaultHostRegistry.Get(c, "local")
		if !ok {
			continue
		}
		anyJ = true
		_, disp := ndupdate.UserFacingVersionLabel(j.TargetVersion, j.State == ndupdate.StateSucceeded, j.TargetVersion)
		errMsg := j.LastError
		if len(errMsg) > 40 {
			errMsg = errMsg[:40] + "…"
		}
		b.WriteString(fmt.Sprintf("<tr><td>%s</td><td><code>%s</code></td><td><code>%s</code></td><td>%s</td></tr>"+nl,
			esc(string(c)), esc(string(j.State)), esc(disp), esc(errMsg)))
	}
	if !anyJ {
		b.WriteString(`<tr><td colspan="4"><i>` + T("ver_jobs_empty") + `</i></td></tr>` + nl)
	}
	b.WriteString("</table>" + nl + nl)
	return b.String()
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func versionsKeyboard() map[string]any {
	rows := [][]map[string]any{}
	// CF-18.1: migrate repair tools only when journal/Required says work is needed.
	if migrate.NeedsOperatorAttention() {
		rows = append(rows,
			[]map[string]any{btn("📋 "+T("migrate_status"), "m:migrate:status", ""), btn("▶️ "+T("migrate_run"), "m:migrate:run", "primary")},
			[]map[string]any{btn("🧹 "+T("migrate_clear"), "m:migrate:clear", "")},
		)
	}
	rows = append(rows, []map[string]any{btn("⬅️ "+parentTools(), "m:tools", "primary"), btn(T("main_menu"), "m:menu", "")})
	return map[string]any{"inline_keyboard": rows}
}

func formatMigrateStatusHTML() string {
	ru := getLang() != "en"
	nl := string([]byte{10})
	rec, err := migrate.LoadJournalPublic()
	var b strings.Builder
	if ru {
		b.WriteString("🧩 <b>Миграции startup</b>" + nl)
	} else {
		b.WriteString("🧩 <b>Startup migrations</b>" + nl)
	}
	if err != nil {
		b.WriteString("⚠️ " + esc(err.Error()) + nl)
		return b.String()
	}
	if len(rec) == 0 {
		b.WriteString("<i>(empty journal)</i>" + nl)
		return b.String()
	}
	for id, r := range rec {
		line := fmt.Sprintf("<code>%s</code> · %s", esc(id), esc(string(r.Status)))
		if r.AppVersion != "" {
			line += " · v" + esc(r.AppVersion)
		}
		if r.Error != "" {
			line += " · <code>" + esc(r.Error) + "</code>"
		}
		b.WriteString("• " + line + nl)
	}
	return b.String()
}

func handleVersionsCB(token string, chat int64, msgID int, data string) {
	ru := getLang() != "en"
	switch {
	case data == "m:ver:refresh":
		reply(token, chat, msgID, formatVersionsHTML(true), versionsKeyboard())
	case data == "m:versions" || data == "m:updates":
		if tryReplyWidget(token, chat, msgID, "versions") {
			return
		}
		reply(token, chat, msgID, formatVersionsHTML(false), versionsKeyboard())
					case data == "m:ver:jobs":
		reply(token, chat, msgID, formatVersionsHTML(false), versionsKeyboard())
	case data == "m:ver:apply":
		if j, ok := ndupdate.DefaultHostRegistry.Get(ndupdate.ComponentNode, "local"); ok {
			switch j.State {
			case ndupdate.StateSucceeded, ndupdate.StateFailed, ndupdate.StateRolledBack, ndupdate.StateCancelled, ndupdate.StateIdle:
			default:
				reply(token, chat, msgID, "❌ "+T("ver_job_active")+": "+string(j.State), versionsKeyboard())
				return
			}
		}
		tag, err := ndupdate.LatestReleaseTag()
		if err != nil {
			reply(token, chat, msgID, "❌ "+esc(err.Error()), versionsKeyboard())
			return
		}
		var msg strings.Builder
		msg.WriteString("⬇️ " + T("ver_confirm") + " <code>" + esc(tag) + "</code>?")
		if ru {
			msg.WriteString("\n\n<b>Флот</b> — prepare → control → egress → pin\n<b>Control</b> — только primary\n<b>Egress</b> — upgrade:v на online secondary (без prepare)")
		} else {
			msg.WriteString("\n\n<b>Fleet</b> — prepare → control → egress → pin\n<b>Control</b> — primary only\n<b>Egress</b> — upgrade:v on online secondaries (no prepare)")
		}
		// HTML tg-buttons (same surface as Versions screen); classic inline_keyboard was invisible there.
		msg.WriteString(`<tg-button-row align="left">`)
		msg.WriteString(`<tg-button type="callback_data" style="primary" data="m:ver:apply:go:` + tag + `">⬇️ Fleet ` + tag + `</tg-button>`)
		msg.WriteString(`</tg-button-row>`)
		msg.WriteString(`<tg-button-row align="left">`)
		msg.WriteString(`<tg-button type="callback_data" data="m:ver:apply:ctl:` + tag + `">Control only</tg-button>`)
		msg.WriteString(`<tg-button type="callback_data" data="m:ver:apply:eg:` + tag + `">Egress only</tg-button>`)
		msg.WriteString(`</tg-button-row>`)
		msg.WriteString(`<tg-button-row align="left">`)
		msg.WriteString(`<tg-button type="callback_data" data="m:versions">⬅️</tg-button>`)
		msg.WriteString(`</tg-button-row>`)
		reply(token, chat, msgID, msg.String(), versionsKeyboard())
	case strings.HasPrefix(data, "m:ver:apply:go:"):
		tag := strings.TrimPrefix(data, "m:ver:apply:go:")
		if _, err := ndupdate.ValidReleaseTag(tag); err != nil {
			reply(token, chat, msgID, "❌ "+T("ver_bad_tag"), versionsKeyboard())
			return
		}
		// Share debounce with widget v_apply (same package-level vApply*).
		// Stamp only after successful schedule — failed schedule must remain retryable.
		vApplyMu.Lock()
		if tag == vApplyLastTag && time.Since(vApplyLastAt) < 2*time.Minute {
			vApplyMu.Unlock()
			reply(token, chat, msgID, "⏳ already scheduled <code>"+esc(tag)+"</code> — wait", versionsKeyboard())
			return
		}
		vApplyMu.Unlock()
		var lines []string
		if err := stack.ScheduleApply(tag); err != nil {
			lines = append(lines, "fleet: ❌ "+err.Error())
		} else {
			vApplyMu.Lock()
			vApplyLastTag = tag
			vApplyLastAt = time.Now()
			vApplyMu.Unlock()
			lines = append(lines, "fleet: ⏳ prepare→commit scheduled "+tag)
		}
		body := "⬇️ <b>Apply</b>" + "\n" + "<pre>" + esc(strings.Join(lines, "\n")) + "</pre>"
		if ru {
			body += "\n<i>Не жать Apply повторно. Обновляется весь флот (online egress).</i>"
		} else {
			body += "\n<i>Do not re-tap Apply. Full fleet (online egress).</i>"
		}
		reply(token, chat, msgID, body, versionsKeyboard())

	case strings.HasPrefix(data, "m:ver:apply:ctl:"):
		tag := strings.TrimPrefix(data, "m:ver:apply:ctl:")
		if _, err := ndupdate.ValidReleaseTag(tag); err != nil {
			reply(token, chat, msgID, "❌ "+T("ver_bad_tag"), versionsKeyboard())
			return
		}
		vApplyMu.Lock()
		if tag == vApplyLastTag && time.Since(vApplyLastAt) < 2*time.Minute {
			vApplyMu.Unlock()
			reply(token, chat, msgID, "⏳ already scheduled <code>"+esc(tag)+"</code> — wait", versionsKeyboard())
			return
		}
		vApplyMu.Unlock()
		if err := stack.ScheduleApplyControlOnly(tag); err != nil {
			reply(token, chat, msgID, "❌ control-only: "+esc(err.Error()), versionsKeyboard())
			return
		}
		vApplyMu.Lock()
		vApplyLastTag = tag
		vApplyLastAt = time.Now()
		vApplyMu.Unlock()
		body := "⬇️ <b>Control-only</b> scheduled <code>" + esc(tag) + "</code>"
		if ru {
			body += "\n<i>Egress не трогается. Для S: Egress only.</i>"
		} else {
			body += "\n<i>Egress unchanged. Use Egress only for secondaries.</i>"
		}
		reply(token, chat, msgID, body, versionsKeyboard())
	case strings.HasPrefix(data, "m:ver:apply:eg:"):
		tag := strings.TrimPrefix(data, "m:ver:apply:eg:")
		if _, err := ndupdate.ValidReleaseTag(tag); err != nil {
			reply(token, chat, msgID, "❌ "+T("ver_bad_tag"), versionsKeyboard())
			return
		}
		ver := strings.TrimPrefix(tag, "v")
		cmd := "upgrade:" + ver
		var queued, offline, failed []string
		for _, d := range secondary.List() {
			id := strings.TrimSpace(d.ID)
			if id == "" {
				continue
			}
			if !secondary.Online(d, 2*time.Minute) {
				offline = append(offline, id)
				continue
			}
			if err := secondary.EnqueueCmd(id, cmd); err != nil {
				failed = append(failed, id+": "+err.Error())
				continue
			}
			queued = append(queued, id)
		}
		var b strings.Builder
		b.WriteString("⬇️ <b>Egress only</b> <code>" + esc(cmd) + "</code>\n")
		if len(queued) > 0 {
			b.WriteString("✅ queued: <code>" + esc(strings.Join(queued, ", ")) + "</code>\n")
		} else {
			b.WriteString("⚠️ nothing queued\n")
		}
		if len(offline) > 0 {
			b.WriteString("offline: <code>" + esc(strings.Join(offline, ", ")) + "</code>\n")
		}
		if len(failed) > 0 {
			b.WriteString("❌ <code>" + esc(strings.Join(failed, "; ")) + "</code>\n")
		}
		if ru {
			b.WriteString("<i>Без prepare. Смотри secondary status / last_cmd.</i>")
		} else {
			b.WriteString("<i>No prepare. Check secondary status / last_cmd.</i>")
		}
		reply(token, chat, msgID, b.String(), versionsKeyboard())

	case data == "m:migrate:status":
		reply(token, chat, msgID, formatMigrateStatusHTML(), versionsKeyboard())
	case data == "m:migrate:run":
		res, err := migrate.RunAll(context.Background())
		msg := formatMigrateStatusHTML()
		if err != nil {
			msg = "❌ " + esc(err.Error()) + "\n" + msg
		} else {
			msg = "✅ ran=" + esc(strings.Join(res.Ran, ",")) + " skipped=" + esc(strings.Join(res.Skipped, ",")) + "\n" + msg
		}
		reply(token, chat, msgID, msg, versionsKeyboard())
	case data == "m:migrate:clear":
		if err := migrate.ClearFailedRecords(); err != nil {
			reply(token, chat, msgID, "❌ "+esc(err.Error()), versionsKeyboard())
			return
		}
		reply(token, chat, msgID, "✅ clear-failed ok\n"+formatMigrateStatusHTML(), versionsKeyboard())
	default:
		if strings.HasPrefix(data, "m:updates:") {
			handleUpdatesCB(token, chat, msgID, data)
			return
		}
		reply(token, chat, msgID, formatVersionsHTML(false), versionsKeyboard())
	}
}
