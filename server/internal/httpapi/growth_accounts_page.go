// growth_accounts_page.go — Reddit 账号连接 / 测试 / 测试帖（assisted 始终可用）。
package httpapi

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strings"

	"pivotpath/server/internal/growthos"
)

func (s *Server) routesGrowthAccountsPage() {
	m := s.mux
	m.HandleFunc("POST /admin/growth/accounts/connect", s.handleGrowthAccountsConnect)
	m.HandleFunc("POST /admin/growth/accounts/{id}/test", s.handleGrowthAccountsTest)
	m.HandleFunc("POST /admin/growth/accounts/{id}/testpost", s.handleGrowthAccountsTestPost)
	m.HandleFunc("POST /api/admin/growth/accounts/{id}/testpost", s.requireAdmin(s.handleGrowthAccountsTestPostAPI))
}

func (s *Server) handleGrowthAccountsPage(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login?next=/admin/growth/accounts", http.StatusFound)
		return
	}
	accounts, _ := s.GrowthOS.ListRedditAccounts()
	var b strings.Builder
	b.WriteString(`<div class="card"><h3>连接 Reddit（不存密码）</h3>
<div class="muted">user_app：在 reddit.com/prefs/apps 建 script app，填 client_id/secret + refresh_token；
无法建 app 时保持 assisted（发帖页 + 复制粘贴 + 回填 live URL）。</div>
<form method="post" action="/admin/growth/accounts/connect" style="display:grid;gap:8px;margin-top:10px;max-width:720px">
<input class="pp-input" name="username" placeholder="Reddit 用户名（不带 u/）">
<select name="mode"><option value="user_app">user_app（自建 app）</option><option value="service_oauth">service_oauth（服务方 app）</option><option value="assisted">assisted（只人工）</option></select>
<input class="pp-input" name="client_id" placeholder="client_id">
<input class="pp-input" name="client_secret" placeholder="client_secret">
<input class="pp-input" name="refresh_token" placeholder="refresh_token（推荐，不用密码）">
<input class="pp-input" name="default_subreddit" placeholder="默认 subreddit，如 college">
<button class="pp-btn" type="submit">保存并测试连接</button></form></div>`)
	b.WriteString(`<div class="card"><h3>已连接账号</h3>`)
	if len(accounts) == 0 {
		b.WriteString(`<div class="muted">还没有连接。没有 app 也能用 assisted：在内容雷达批准后点「推入工作流」即可生成人工任务。</div>`)
	} else {
		b.WriteString(`<table><tr><th>账号</th><th>模式</th><th>karma</th><th>年龄(天)</th><th>默认 sub</th><th>状态</th><th>操作</th></tr>`)
		for _, a := range accounts {
			fmt.Fprintf(&b, `<tr><td>u/%s</td><td>%s</td><td>%d</td><td>%d</td><td>%s</td><td>%s</td>
<td><form method="post" action="/admin/growth/accounts/%s/test" style="display:inline"><button class="pp-btn ghost">Test connection</button></form></td></tr>`,
				html.EscapeString(a.Username), a.Mode, a.Karma, a.AgeDays, html.EscapeString(a.Subreddit), a.Status, a.ID)
		}
		b.WriteString(`</table>`)
		if a := accounts[0]; a.Username != "" {
			fmt.Fprintf(&b, `<div class="card" style="margin-top:12px"><h3>发测试帖（真发到 Reddit）</h3>
<form method="post" action="/admin/growth/accounts/%s/testpost" style="display:grid;gap:8px;max-width:720px">
<input class="pp-input" name="subreddit" value="%s" placeholder="subreddit">
<input class="pp-input" name="title" value="NotetoOffer connection test" placeholder="title">
<textarea class="pp-input" name="text" rows="4">This is an automated connection test from NotetoOffer. Will delete after verification.</textarea>
<button class="pp-btn" type="submit">发测试帖并返回 live URL</button></form>
<div class="muted">失败会自动生成 assisted 待办，不会假装成功。</div></div>`, a.ID, html.EscapeString(a.Subreddit))
		}
	}
	b.WriteString(`</div>`)
	s.writeAdminShell(w, "growthaccounts", "Reddit 账号", "连接 / 测试 / 发测试帖；assisted 始终可用。", b.String())
}

func (s *Server) handleGrowthAccountsConnect(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	in := growthos.RedditConnectInput{
		Mode: r.FormValue("mode"), Username: r.FormValue("username"),
		ClientID: r.FormValue("client_id"), ClientSecret: r.FormValue("client_secret"),
		RefreshToken: r.FormValue("refresh_token"), DefaultSubreddit: r.FormValue("default_subreddit"),
	}
	if _, err := s.GrowthOS.ConnectReddit(r.Context(), in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/admin/growth/accounts", http.StatusFound)
}

func (s *Server) handleGrowthAccountsTest(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	if _, err := s.GrowthOS.TestRedditAccount(r.Context(), r.PathValue("id")); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/admin/growth/accounts", http.StatusFound)
}

func (s *Server) handleGrowthAccountsTestPost(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	out, err := s.GrowthOS.TestPost(r.Context(), r.PathValue("id"), r.FormValue("subreddit"), r.FormValue("title"), r.FormValue("text"))
	if err != nil {
		s.writeAdminShell(w, "growthaccounts", "测试帖失败", "已生成 assisted 待办。", `<div class="card">`+html.EscapeString(err.Error())+`</div><p><a href="/admin/growth/accounts">返回</a></p>`)
		return
	}
	live, _ := out["live_url"].(string)
	s.writeAdminShell(w, "growthaccounts", "测试帖已发布", "live URL 已回填，可点开验证。",
		`<div class="card"><b>live URL：</b><a href="`+html.EscapeString(live)+`" target="_blank">`+html.EscapeString(live)+`</a>
<div class="muted">subreddit: `+html.EscapeString(fmt.Sprint(out["subreddit"]))+`</div></div><p><a href="/admin/growth/accounts">返回</a></p>`)
}

func (s *Server) handleGrowthAccountsTestPostAPI(w http.ResponseWriter, r *http.Request) {
	var in struct{ Subreddit, Title, Text string }
	_ = json.NewDecoder(r.Body).Decode(&in)
	out, err := s.GrowthOS.TestPost(r.Context(), r.PathValue("id"), in.Subreddit, in.Title, in.Text)
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, out)
}
