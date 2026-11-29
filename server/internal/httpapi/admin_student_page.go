package httpapi

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/studentresume"
)

// handleStudentLinePage 学生评审/重写独立线（r37）：只展示 studentresume 表/slot/绑定，
// 不混普通 P1/P2 流程。
func (s *Server) handleStudentLinePage(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	type counts struct{ reviews, rewrites, versions, assets int }
	var c counts
	_ = s.Store.DB.QueryRow(`SELECT
		(SELECT COUNT(*) FROM student_review_runs),
		(SELECT COUNT(*) FROM student_rewrite_runs),
		(SELECT COUNT(*) FROM student_resume_history),
		(SELECT COUNT(*) FROM student_review_assets)`).Scan(&c.reviews, &c.rewrites, &c.versions, &c.assets)
	var b strings.Builder
	b.WriteString(introLine("学生评审/重写独立线：独立表、独立 Prompt、独立模型绑定/额度；不读普通 P1/P2 节点与表，也不改旧学生接口。", "低频（学生线上线/排查）", "学生产品 + 平台工程"))
	b.WriteString(`<h1>学生线</h1>`)
	flag := "关闭"
	if s.Entitlements != nil && s.Entitlements.Enabled("feature.student_review_v2") {
		flag = "开启"
	}
	fmt.Fprintf(&b, `<div class="pp-card"><h3>学生评审 v2 开关</h3><div class="pp-muted">feature.student_review_v2 = <b>%s</b>（关闭时 /api/student/resume/v2/* 全部 409 FEATURE_DISABLED；与 feature.student_mode 区分）。改开关：<a href="/admin/product/config">配置中心 → feature.*</a></div></div>`, esc(flag))
	b.WriteString(`<div class="pp-card"><h3>独立边界</h3><div class="pp-muted">API 前缀 <code>/api/student/resume/v2/*</code>；表前缀 <code>student_resume_* / student_review_* / student_rewrite_*</code>；Prompt <code>P1_STUDENT_EN / P2_STUDENT_EN</code>（学生圆桌已下线）。普通 P1_REVIEW_EN/P2_REWRITE_EN 与学生线互不影响。</div>`)
	fmt.Fprintf(&b, `<div class="pp-grid" style="margin-top:10px"><div class="pp-card"><b>%d</b><div class="pp-muted">学生评审 run</div></div><div class="pp-card"><b>%d</b><div class="pp-muted">学生重写 run</div></div><div class="pp-card"><b>%d</b><div class="pp-muted">学生历史版本</div></div><div class="pp-card"><b>%d</b><div class="pp-muted">评审资产</div></div></div></div>`, c.reviews, c.rewrites, c.versions, c.assets)
	// Prompt slots
	b.WriteString(`<div class="pp-card"><h3>学生 Prompt 槽位</h3><div class="pp-muted">独立注册；普通 Prompt 页也会分组显示，不会混入职场线。</div><table><tr><th>槽位</th><th>用途</th><th>当前版本</th><th>来源</th><th>checksum</th><th>操作</th></tr>`)
	for _, v := range s.promptSlotViews() {
		if v.Kind != "student" {
			continue
		}
		fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td class="pp-muted">%s</td><td>v%d</td><td>%s</td><td><code>%s</code></td><td><a href="/admin/platform/prompts?slot=%s">编辑 / 查看</a></td></tr>`,
			esc(v.Slot), esc(shortText(v.Purpose, 100)), v.CurrentVer, esc(promptSourceLabel(v)), esc(orStr3(v.CurrentSum, v.DefaultSum)), esc(v.Slot))
	}
	b.WriteString(`</table></div>`)
	// Model binding source
	b.WriteString(`<div class="pp-card"><h3>学生模型绑定（override / global）</h3><div class="pp-muted">只读学生节点；改绑在 <a href="/admin/platform/ai">AI 模型与路由</a> / <a href="/admin/platform/flow?line=student">学生数据流</a>。</div><table><tr><th>节点</th><th>当前生效</th><th>来源</th><th>override</th></tr>`)
	for _, p := range studentresume.PromptSlots() {
		prov, model, from := s.effectiveLLMRoute(p.Slot)
		src := map[string]string{"db_node": "override", "global": "global", "node": "server.json node", "default": "server.json default", "legacy": "unconfigured"}[from]
		ov := "—"
		if s.hasNodeOverride(p.Slot) {
			if name, _, _, ok := s.dbNodeBinding(p.Slot); ok {
				ov = name
			} else {
				ov = "已绑定（条目失效）"
			}
		}
		cur := strings.TrimSpace(prov + "/" + model)
		if cur == "" {
			cur = "未配置（调用即报错）"
		}
		fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td><code>%s</code></td><td>%s</td><td class="pp-muted">%s</td></tr>`, esc(p.Slot), esc(cur), esc(orStr3(src, "未配置")), esc(ov))
	}
	b.WriteString(`</table></div>`)
	// Recent runs
	b.WriteString(`<div class="pp-card"><h3>最近学生评审</h3><table><tr><th>review_id</th><th>状态</th><th>prompt_version</th><th>创建</th></tr>`)
	if rows, err := s.Store.DB.Query(`SELECT id,status,prompt_version,created_at FROM student_review_runs ORDER BY created_at DESC LIMIT 10`); err == nil {
		for rows.Next() {
			var id, st, pv, at string
			if rows.Scan(&id, &st, &pv, &at) == nil {
				fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%s</td><td class="pp-muted">%s</td><td class="pp-muted">%s</td></tr>`, esc(id), esc(st), esc(orStr3(pv, "—")), esc(at))
			}
		}
		rows.Close()
	}
	b.WriteString(`</table></div>`)
	// Quota snapshot (student_usage is student-only; ordinary quota untouched)
	b.WriteString(`<div class="pp-card"><h3>学生额度用量（student_usage）</h3><div class="pp-muted">学生线 grants：student_review / student_generate / student_roundtable / student_align；无 SKU 额度时出厂免费 review=1、generate=1、roundtable=0、align=1。普通 quota 不参与。</div><table><tr><th>账号</th><th>feature</th><th>窗口</th><th>已用</th></tr>`)
	if rows, err := s.Store.DB.Query(`SELECT account_id,feature,window_key,used FROM student_usage WHERE feature LIKE 'student_%' ORDER BY updated_at DESC LIMIT 20`); err == nil {
		for rows.Next() {
			var acc, f, win string
			var used int
			if rows.Scan(&acc, &f, &win, &used) == nil {
				fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%s</td><td>%s</td><td>%d</td></tr>`, esc(acc), esc(f), esc(win), used)
			}
		}
		rows.Close()
	}
	b.WriteString(`</table></div>`)
	// r46c：学生 SKU grants 只读可见（邀请码/购买会按该 SKU 发放）。
	b.WriteString(`<div class="pp-card"><h3>学生 SKU grants（catalog.skus）</h3><div class="pp-muted">student_season / student_annual 为 standard 层；邀请码可选择按这些 SKU 发放。改 grants 到「产品 → SKU 与权益」。</div><table><tr><th>SKU</th><th>名称</th><th>tier</th><th>价格</th><th>student_* grants</th></tr>`)
	for _, it := range configcatalog.LoadCatalogSKUs(s.Store.DB) {
		if !strings.HasPrefix(it.ID, "student_") {
			continue
		}
		keys := []string{}
		for k, v := range it.Grants {
			if strings.HasPrefix(k, "student_") {
				keys = append(keys, fmt.Sprintf("%s=%d", k, v))
			}
		}
		sort.Strings(keys)
		fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%s</td><td>%s</td><td>%.2f %s</td><td class="pp-muted">%s</td></tr>`,
			esc(it.ID), esc(it.Name), esc(it.Tier), it.Price, esc(it.Currency), esc(strings.Join(keys, ", ")))
	}
	b.WriteString(`</table></div>`)
	s.finalPage(w, r, "student", "学生线", "独立学生评审/重写服务、Prompt、模型绑定与额度", b.String())
}
