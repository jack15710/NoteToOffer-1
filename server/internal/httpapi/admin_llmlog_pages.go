// admin_llmlog_pages.go — 运营后台「平台 → LLM 调用」页（r99）。
//
// 目的：让运营/工程直接在后台按日期+槽位查看**每一次 LLM 调用的请求与响应全文**，
// 不用再进服务器文件系统翻 data/llm_logs。数据源是 llm.CallLogger 落盘的 body/res 成对文件，
// 本页只读，不做任何写操作；密钥在留证时已脱敏（只出现掩码 + $LLM_API_KEY 占位）。
package httpapi

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"pivotpath/server/internal/llmlog"
)

const llmLogPageSize = 200

// handleLLMLogsPage GET /admin/os/llm-logs
func (s *Server) handleLLMLogsPage(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	root := llmlog.Root(s.DataDir)
	dates := llmlog.Dates(root)
	today := ""
	if len(dates) > 0 {
		today = dates[0]
	}
	date := strings.TrimSpace(r.URL.Query().Get("date"))
	if date == "" {
		date = today
	}
	slot := strings.TrimSpace(r.URL.Query().Get("slot"))
	onlyFail := r.URL.Query().Get("fail") == "1"

	entries, err := llmlog.List(root, date, slot, llmLogPageSize)
	if err != nil {
		s.finalPage(w, r, "llmlogs", "LLM 调用", "读取失败", `<div class="pp-card">`+esc(err.Error())+`</div>`)
		return
	}
	if onlyFail {
		kept := entries[:0]
		for _, e := range entries {
			if !e.OK {
				kept = append(kept, e)
			}
		}
		entries = kept
	}

	// 日期下拉 + 槽位筛选（GET 表单，保持简单可分享）
	opts := make([]string, 0, len(dates))
	for _, d := range dates {
		sel := ""
		if d == date {
			sel = " selected"
		}
		opts = append(opts, `<option value="`+esc(d)+`"`+sel+`>`+esc(d)+`</option>`)
	}
	if len(opts) == 0 {
		opts = append(opts, `<option value="">（还没有调用留证）</option>`)
	}
	form := `<form method="get" action="/admin/os/llm-logs" style="display:flex;gap:8px;flex-wrap:wrap;align-items:center;margin-bottom:12px">
<label class="pp-muted">日期</label><select class="pp-input" name="date">` + strings.Join(opts, "") + `</select>
<label class="pp-muted">槽位</label><input class="pp-input" name="slot" value="` + esc(slot) + `" placeholder="P1_REVIEW_ZH / P2_REWRITE_EN …" style="min-width:220px">
<label class="pp-muted"><input type="checkbox" name="fail" value="1"` + checked(onlyFail) + `> 只看失败</label>
<button class="pp-btn" type="submit">筛选</button>
<span class="pp-muted">来源：data/llm_logs/` + esc(date) + `/（body+res 成对，KEY 已脱敏）</span>
</form>`

	rows := make([]string, 0, len(entries))
	fails := 0
	for _, e := range entries {
		if !e.OK {
			fails++
		}
		status := `<span class="pp-success">OK</span>`
		if !e.OK {
			status = `<span style="color:#B91C1C;font-weight:600">FAIL</span>`
		}
		link := "/admin/os/llm-logs/view?date=" + url.QueryEscape(e.Date) + "&base=" + url.QueryEscape(e.Base)
		rows = append(rows, "<tr>"+
			"<td>"+esc(shortTime(e.StartedAt))+"</td>"+
			"<td>"+esc(e.Slot)+"</td>"+
			"<td>"+esc(e.Model)+"</td>"+
			"<td style='text-align:right'>"+strconv.FormatInt(e.DurationMS/1000, 10)+"s</td>"+
			"<td style='text-align:right'>"+strconv.Itoa(e.TokensIn)+"</td>"+
			"<td style='text-align:right'>"+strconv.Itoa(e.TokensOut)+"</td>"+
			"<td style='text-align:right'>"+strconv.Itoa(e.ContentChars)+"</td>"+
			"<td>"+status+" "+esc(e.FinishReason)+"</td>"+
			"<td><a href='"+link+"'>看请求/响应</a></td>"+
			"</tr>")
	}
	if len(rows) == 0 {
		rows = append(rows, `<tr><td colspan="9" class="pp-muted">这一天没有匹配的调用记录（或 model.llm_log.enabled=false）</td></tr>`)
	}

	body := `<div class="pp-card">` + form +
		fmt.Sprintf(`<div class="pp-muted" style="margin-bottom:8px">共 %d 条，失败 %d 条（最多展示 %d 条；完整留证看 data/llm_logs）</div>`, len(entries), fails, llmLogPageSize) +
		`<div class="table-scroll"><table><thead><tr>
<th>时间</th><th>槽位</th><th>模型</th><th>耗时</th><th>入 tok</th><th>出 tok</th><th>输出字符</th><th>结果</th><th></th>
</tr></thead><tbody>` + strings.Join(rows, "") + `</tbody></table></div></div>`

	s.finalPage(w, r, "llmlogs", "LLM 调用",
		"每次真实模型调用的请求与响应全文（按天落盘，KEY 已脱敏）。排障顺序：先看失败行 → 打开详情比对输入输出。", body)
}

// handleLLMLogViewPage GET /admin/os/llm-logs/view?date=&base=
func (s *Server) handleLLMLogViewPage(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	root := llmlog.Root(s.DataDir)
	date := strings.TrimSpace(r.URL.Query().Get("date"))
	base := strings.TrimSpace(r.URL.Query().Get("base"))
	d, err := llmlog.Load(root, date, base)
	if err != nil {
		s.finalPage(w, r, "llmlogs", "LLM 调用详情", "读取失败",
			`<div class="pp-card">`+esc(err.Error())+` · <a href="/admin/os/llm-logs">返回列表</a></div>`)
		return
	}

	req := llmlog.PrettyJSON(d.RequestJSON)
	res := llmlog.PrettyJSON(d.ResponseJSON)
	content := llmlog.PrettyJSON(d.Content)

	status := `<span class="pp-success">OK</span>`
	if !d.OK {
		status = `<span style="color:#B91C1C;font-weight:600">FAIL</span>`
	}
	meta := `<div class="pp-card"><table>
<tr><th style="width:120px">槽位 / 模型</th><td>` + esc(d.Slot) + ` / ` + esc(d.Model) + `</td></tr>
<tr><th>开始 / 耗时</th><td>` + esc(d.StartedAt) + ` · ` + strconv.FormatInt(d.DurationMS, 10) + ` ms</td></tr>
<tr><th>tokens</th><td>入 ` + strconv.Itoa(d.TokensIn) + ` · 出 ` + strconv.Itoa(d.TokensOut) + `</td></tr>
<tr><th>HTTP / 结束原因</th><td>` + strconv.Itoa(d.HTTPStatus) + ` · ` + esc(d.FinishReason) + ` · ` + status + `</td></tr>
<tr><th>输出字符</th><td>` + strconv.Itoa(d.ContentChars) + `</td></tr>
<tr><th>文件</th><td><code>` + esc(d.Date+"/"+d.Base) + `</code> · <a href="/admin/os/llm-logs?date=` + url.QueryEscape(d.Date) + `">返回列表</a></td></tr>
</table></div>`

	body := meta +
		block("① 请求（发给模型的完整 body）", req) +
		block("② 响应正文（模型输出 content）", content) +
		block("③ 响应元数据（tokens/耗时/curl）", res)

	s.finalPage(w, r, "llmlogs", "LLM 调用 · "+d.Slot,
		"对照「请求」与「响应正文」定位问题：输入缺字段 / 输出越界 / 截断 / 校验失败。", body)
}

// block 一个可折叠的大文本块（<pre> 保格式，长文本自动截断并提供原文链接提示）。
func block(title, text string) string {
	if strings.TrimSpace(text) == "" {
		text = "（空）"
	}
	return `<div class="pp-card" style="margin-top:12px"><h3>` + esc(title) + `</h3>
<pre style="white-space:pre-wrap;word-break:break-word;max-height:520px;overflow:auto;background:#0F172A;color:#E2E8F0;padding:14px;border-radius:10px;font:12px/1.55 ui-monospace,SFMono-Regular,Menlo,monospace">` + esc(text) + `</pre></div>`
}

func shortTime(s string) string {
	if len(s) >= 19 {
		return s[11:19]
	}
	return s
}

func checked(on bool) string {
	if on {
		return " checked"
	}
	return ""
}

// sortStringsDesc 供测试/未来扩展使用。
func sortStringsDesc(in []string) []string {
	out := append([]string{}, in...)
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out
}
