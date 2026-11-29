// opsplan_pages.go — 运营计划编排页面（/admin/os/plans）。
package httpapi

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strings"

	"pivotpath/server/internal/opsplan"
)

func (s *Server) routesOpsPlan() {
	m := s.mux
	// 页面
	m.HandleFunc("GET /admin/os/plans", s.handlePlansPage)
	m.HandleFunc("GET /admin/os/plans/{id}", s.handlePlanDetail)
	m.HandleFunc("POST /admin/os/plans/create", s.handlePlanCreateForm)
	m.HandleFunc("POST /admin/os/plans/{id}/run", s.handlePlanRunForm)
	m.HandleFunc("POST /admin/os/plans/{id}/pause", s.handlePlanStatusForm("paused"))
	m.HandleFunc("POST /admin/os/plans/{id}/resume", s.handlePlanStatusForm("active"))
	m.HandleFunc("POST /admin/os/plans/{id}/update", s.handlePlanUpdateForm)
	// API
	m.HandleFunc("GET /api/admin/ops/plans", s.requireAdmin(s.handlePlansAPI))
	m.HandleFunc("GET /api/admin/ops/templates", s.requireAdmin(s.handlePlanTemplatesAPI))
	m.HandleFunc("POST /api/admin/ops/plans", s.requireAdmin(s.handlePlanCreateAPI))
	m.HandleFunc("POST /api/admin/ops/plans/{id}/run", s.requireAdmin(s.handlePlanRunAPI))
	m.HandleFunc("POST /api/admin/ops/plans/{id}/status", s.requireAdmin(s.handlePlanStatusAPI))
}

func (s *Server) handlePlansPage(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login?next=/admin/os/plans", http.StatusFound)
		return
	}
	_ = s.OSPlan.EnsureSchema()
	_, _ = s.OSPlan.EnsureDefaultPlans()
	plans, err := s.OSPlan.List()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	tpls := []opsplan.Plan{}
	inst := []opsplan.Plan{}
	for _, p := range plans {
		if strings.HasPrefix(p.ID, "tpl_") {
			tpls = append(tpls, p)
		} else {
			inst = append(inst, p)
		}
	}
	var b strings.Builder
	b.WriteString(`<div class="pp-card"><h3>从默认模板新建</h3><div class="pp-muted">8 个渠道模板；创建后可改 cron/板块。</div>`)
	b.WriteString(`<form method="post" action="/admin/os/plans/create" style="display:grid;gap:8px;margin-top:10px;max-width:760px">
<select name="template_id">`)
	for _, t := range tpls {
		fmt.Fprintf(&b, `<option value="%s">%s · %s（%s %s）</option>`, t.ID, html.EscapeString(t.Name), t.Channel, t.Cron, t.Timezone)
	}
	b.WriteString(`</select>
<input class="pp-input" name="name" placeholder="计划名（可空）">
<input class="pp-input" name="cron" placeholder="cron，如 0 10 * * 2,4（可空）">
<input class="pp-input" name="target" placeholder="板块/受众，如 r/college（可空）">
<button class="pp-btn" type="submit">创建计划</button></form></div>`)
	b.WriteString(`<div class="pp-card"><h3>我的计划（` + fmt.Sprint(len(inst)) + `）</h3>`)
	if len(inst) == 0 {
		b.WriteString(`<div class="pp-muted">还没有计划：从上面的模板创建一个。</div>`)
	} else {
		b.WriteString(`<table><tr><th>计划</th><th>渠道</th><th>板块/受众</th><th>cron</th><th>状态</th><th>下次运行</th><th>最近运行</th><th>操作</th></tr>`)
		for _, p := range inst {
			next := p.NextRunAt
			if next == "" {
				next = "—"
			}
			fmt.Fprintf(&b, `<tr><td><a href="/admin/os/plans/%s">%s</a></td><td>%s</td><td>%s</td><td><code>%s</code><div class="pp-muted">%s</div></td>
<td>%s</td><td>%s</td><td>%s</td><td>
<form method="post" action="/admin/os/plans/%s/run" style="display:inline"><button class="pp-btn">Run now</button></form>
<form method="post" action="/admin/os/plans/%s/pause" style="display:inline"><button class="pp-btn ghost">Pause</button></form>
<form method="post" action="/admin/os/plans/%s/resume" style="display:inline"><button class="pp-btn ghost">Resume</button></form>
<form method="post" action="/admin/os/plans/%s/duplicate" style="display:inline"><button class="pp-btn ghost">Duplicate</button></form>
</td></tr>`, p.ID, html.EscapeString(p.Name), p.Channel, html.EscapeString(p.Target), html.EscapeString(p.Cron),
				html.EscapeString(p.Timezone), p.Status, html.EscapeString(next), html.EscapeString(p.LastRunAt),
				p.ID, p.ID, p.ID, p.ID)
		}
		b.WriteString(`</table>`)
	}
	b.WriteString(`</div>`)
	runs, _ := s.OSPlan.ListRuns("", 20)
	b.WriteString(`<div class="pp-card"><h3>最近运行</h3>`)
	if len(runs) == 0 {
		b.WriteString(`<div class="pp-muted">还没有运行记录。</div>`)
	} else {
		b.WriteString(`<table><tr><th>计划</th><th>状态</th><th>开始</th><th>live URL</th><th>错误</th></tr>`)
		for _, run := range runs {
			live := "—"
			if run.LiveURL != "" {
				live = `<a href="` + html.EscapeString(run.LiveURL) + `">打开</a>`
			}
			fmt.Fprintf(&b, `<tr><td><a href="/admin/os/plans/%s">%s</a></td><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>`,
				run.PlanID, html.EscapeString(run.PlanID), run.Status, html.EscapeString(run.StartedAt), live, html.EscapeString(run.Error))
		}
		b.WriteString(`</table>`)
	}
	b.WriteString(`</div>`)
	s.writeAdminShell(w, "plans", "运营计划", "所有渠道默认工作流：cron/板块/账号/审批/发布/日志。", b.String())
}

func (s *Server) handlePlanDetail(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login?next=/admin/os/plans", http.StatusFound)
		return
	}
	p, err := s.OSPlan.Get(r.PathValue("id"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	runs, _ := s.OSPlan.ListRuns(p.ID, 10)
	var b strings.Builder
	fmt.Fprintf(&b, `<div class="pp-card"><h3>%s</h3><div class="pp-muted">%s · 审批 %s · 来源 %s</div>
<form method="post" action="/admin/os/plans/%s/update" style="display:grid;gap:8px;margin-top:10px;max-width:680px">
<input class="pp-input" name="cron" value="%s">
<input class="pp-input" name="target" value="%s">
<button class="pp-btn">保存（立即重算下次运行）</button></form>
<div class="pp-muted">时区 %s · 状态 %s · 下次运行 %s</div></div>`,
		html.EscapeString(p.Name), p.Channel, p.Approver, p.Source, p.ID, html.EscapeString(p.Cron),
		html.EscapeString(p.Target), p.Timezone, p.Status, html.EscapeString(p.NextRunAt))
	var steps []opsplan.Step
	for _, run := range runs {
		st, _ := s.OSPlan.ListSteps(run.ID)
		steps = append(steps, st...)
		_ = st
	}
	b.WriteString(`<div class="pp-card"><h3>运行日志</h3>`)
	if len(runs) == 0 {
		b.WriteString(`<div class="pp-muted">还没有运行。</div>`)
	} else {
		for _, run := range runs {
			fmt.Fprintf(&b, `<div style="margin:10px 0"><b>%s</b> <span class="pp-badge">%s</span> <span class="pp-muted">%s</span>`, html.EscapeString(run.ID), run.Status, html.EscapeString(run.StartedAt))
			if run.LiveURL != "" {
				fmt.Fprintf(&b, ` <a href="%s">live URL</a>`, html.EscapeString(run.LiveURL))
			}
			if run.Error != "" {
				fmt.Fprintf(&b, ` <span class="pp-badge risk-high">%s</span>`, html.EscapeString(run.Error))
			}
			b.WriteString(`</div>`)
			st, _ := s.OSPlan.ListSteps(run.ID)
			if len(st) > 0 {
				b.WriteString(`<table><tr><th>步骤</th><th>状态</th><th>详情</th></tr>`)
				for _, x := range st {
					fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>%s</td></tr>`, x.Node, x.Status, html.EscapeString(x.Detail))
				}
				b.WriteString(`</table>`)
			}
		}
	}
	b.WriteString(`</div>`)
	_ = steps
	s.writeAdminShell(w, "plans", "计划 · "+p.Name, "编辑 cron/板块，改动立即生效。", b.String())
}

func (s *Server) handlePlanCreateForm(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	p, err := s.OSPlan.CreateFromTemplate(r.FormValue("template_id"), r.FormValue("name"), r.FormValue("cron"), r.FormValue("target"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/admin/os/plans/"+p.ID, http.StatusFound)
}

func (s *Server) handlePlanRunForm(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	run, err := s.OSPlan.RunNow(r.Context(), r.PathValue("id"), r.FormValue("candidate_id"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/admin/os/plans/"+run.PlanID, http.StatusFound)
}

func (s *Server) handlePlanStatusForm(status string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.osAuthed(r) {
			http.Redirect(w, r, "/admin/os/login", http.StatusFound)
			return
		}
		if _, err := s.OSPlan.SetStatus(r.PathValue("id"), status); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, "/admin/os/plans", http.StatusFound)
	}
}

func (s *Server) handlePlanUpdateForm(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	if _, err := s.OSPlan.Update(r.PathValue("id"), r.FormValue("cron"), r.FormValue("target"), ""); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/admin/os/plans/"+r.PathValue("id"), http.StatusFound)
}

// handlePlanTemplatesAPI 8 个运营模板（后台最终验收：模板数量/渠道/assisted 默认）。
func (s *Server) handlePlanTemplatesAPI(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"templates": opsplan.Templates()})
}

func (s *Server) handlePlansAPI(w http.ResponseWriter, r *http.Request) {
	plans, err := s.OSPlan.List()
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"plans": plans})
}

func (s *Server) handlePlanCreateAPI(w http.ResponseWriter, r *http.Request) {
	var in struct{ TemplateID, Name, Cron, Target string }
	_ = json.NewDecoder(r.Body).Decode(&in)
	p, err := s.OSPlan.CreateFromTemplate(in.TemplateID, in.Name, in.Cron, in.Target)
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, p)
}

func (s *Server) handlePlanRunAPI(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CandidateID string `json:"candidate_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	run, err := s.OSPlan.RunNow(r.Context(), r.PathValue("id"), in.CandidateID)
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, run)
}

func (s *Server) handlePlanStatusAPI(w http.ResponseWriter, r *http.Request) {
	var in struct{ Status string }
	_ = json.NewDecoder(r.Body).Decode(&in)
	p, err := s.OSPlan.SetStatus(r.PathValue("id"), in.Status)
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, p)
}
