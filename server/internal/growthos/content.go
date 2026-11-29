package growthos

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

/* ---------- DTO ---------- */

// ContentBrief 内容生成 brief。
type ContentBrief struct {
	CampaignID    string  `json:"campaign_id"`
	Platform      string  `json:"platform"`
	Goal          string  `json:"goal"`
	Audience      string  `json:"audience"`
	Tone          string  `json:"tone"`
	Language      string  `json:"language"`
	Brief         string  `json:"brief"`
	Variants      int     `json:"variants"`
	PromptVersion string  `json:"prompt_version"`
	ModelName     string  `json:"model_name"`
	Temperature   float64 `json:"temperature"`
}

// ContentVariant 内容版本。
type ContentVariant struct {
	ID            string            `json:"id"`
	CampaignID    string            `json:"campaign_id"`
	Platform      string            `json:"platform"`
	Title         string            `json:"title"`
	Body          string            `json:"body"`
	ModelName     string            `json:"model_name"`
	PromptVersion string            `json:"prompt_version"`
	Status        string            `json:"status"`
	VariantLabel  string            `json:"variant_label"`
	Temperature   float64           `json:"temperature"`
	RiskFlags     []string          `json:"risk_flags"`
	UTM           map[string]string `json:"utm"`
	CreatedBy     string            `json:"created_by"`
	ApprovedBy    string            `json:"approved_by"`
	ApprovedAt    string            `json:"approved_at"`
	CreatedAt     string            `json:"created_at"`
}

const contentColumns = `id, campaign_id, platform, title, body, model_name, temperature, prompt_version,
	risk_flags_json, utm_json, status, variant_label, created_by, approved_by, approved_at, created_at`

func scanContent(sc rowScanner) (ContentVariant, error) {
	var c ContentVariant
	var risk, utm string
	err := sc.Scan(&c.ID, &c.CampaignID, &c.Platform, &c.Title, &c.Body, &c.ModelName,
		&c.Temperature, &c.PromptVersion, &risk, &utm, &c.Status, &c.VariantLabel,
		&c.CreatedBy, &c.ApprovedBy, &c.ApprovedAt, &c.CreatedAt)
	if err != nil {
		return ContentVariant{}, err
	}
	c.RiskFlags = decodeStringSlice(risk)
	c.UTM = decodeStringMap(utm)
	return c, nil
}

/* ---------- 平台策略 ---------- */

// normalizePlatform 平台名归一 + 白名单校验。
func normalizePlatform(raw string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(raw))
	switch p {
	case "twitter":
		p = "x"
	case "ig":
		p = "instagram"
	case "mail":
		p = "email"
	}
	switch p {
	case "x", "email", "reddit", "tiktok", "linkedin", "instagram":
		return p, nil
	}
	return "", Err("BAD_REQUEST", "不支持的平台："+raw)
}

// isDirectPlatform x / email 可直发；其余为 assisted（禁止自动登录/模拟点击）。
func isDirectPlatform(platform string) bool {
	return platform == "x" || platform == "email" || platform == "reddit"
}

/* ---------- 生成 ---------- */

// contentLLMOut G1 输出契约：{"variants":[{"title","body"}...]}。
type contentLLMOut struct {
	Variants []struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	} `json:"variants"`
}

type contentDraft struct {
	Title string
	Body  string
}

// GenerateContent 生成内容版本：先试 LLM（slot G1），失败回落平台差异化模板；
// 所有产物强制过 compliance lint（违规 → risk_flags + status=pending）。
func (s *Service) GenerateContent(ctx context.Context, b ContentBrief) ([]ContentVariant, error) {
	platform, err := normalizePlatform(b.Platform)
	if err != nil {
		// 未指定平台时按 X 生成，便于离线 demo 直接调用。
		if strings.TrimSpace(b.Platform) == "" {
			platform = "x"
		} else {
			return nil, err
		}
	}
	campaignID := strings.TrimSpace(b.CampaignID)
	if campaignID != "" {
		var n int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM campaigns WHERE id=?`, campaignID).Scan(&n); err != nil {
			return nil, internalErr("生成内容", err)
		}
		if n == 0 {
			return nil, Err("NOT_FOUND", "campaign 不存在")
		}
	}

	n := b.Variants
	if n <= 0 {
		n = 3
	}
	if n > 6 {
		n = 6
	}
	temp := b.Temperature
	if temp == 0 {
		temp = 0.7
	}
	if temp < 0 {
		temp = 0
	}
	if temp > 2 {
		temp = 2
	}
	promptVersion := strings.TrimSpace(b.PromptVersion)
	if promptVersion == "" {
		promptVersion = "g1-v1"
	}

	var drafts []contentDraft
	modelName := "template"
	if s.LLM != nil {
		vars := map[string]string{
			"campaign_id":    campaignID,
			"platform":       platform,
			"goal":           strings.TrimSpace(b.Goal),
			"audience":       strings.TrimSpace(b.Audience),
			"tone":           strings.TrimSpace(b.Tone),
			"language":       strings.TrimSpace(b.Language),
			"brief":          strings.TrimSpace(b.Brief),
			"variants":       strconv.Itoa(n),
			"prompt_version": promptVersion,
		}
		var out contentLLMOut
		if err := s.LLM.CompleteJSON(withCtx(ctx), "", "G1", vars, &out); err == nil {
			for _, v := range out.Variants {
				title := strings.TrimSpace(v.Title)
				body := strings.TrimSpace(v.Body)
				if title == "" && body == "" {
					continue
				}
				drafts = append(drafts, contentDraft{Title: title, Body: body})
			}
		}
		if len(drafts) > 0 {
			modelName = strings.TrimSpace(b.ModelName)
			if modelName == "" {
				modelName = "llm"
			}
		}
	}
	if len(drafts) == 0 {
		drafts = templateDrafts(b, platform, n)
	} else if len(drafts) > n {
		drafts = drafts[:n]
	} else if len(drafts) < n {
		drafts = append(drafts, templateDrafts(b, platform, n-len(drafts))...)
	}
	if len(drafts) == 0 {
		return nil, Err("INTERNAL", "内容生成失败：无可用产物")
	}

	now := s.now()
	nowStr := ts(now)
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, internalErr("生成内容", err)
	}
	defer func() { _ = tx.Rollback() }()

	out := make([]ContentVariant, 0, len(drafts))
	for i, d := range drafts {
		label := string(rune('A' + i))
		flags := lintContent(platform, d.Title, d.Body)
		status := "draft"
		if len(flags) > 0 {
			status = "pending" // 人工必审
		}
		riskJSON, jerr := marshalJSON(flags)
		if jerr != nil {
			return nil, internalErr("生成内容", jerr)
		}
		utm := buildUTM(platform, campaignID, label)
		utmJSON, jerr := marshalJSON(utm)
		if jerr != nil {
			return nil, internalErr("生成内容", jerr)
		}
		id := newID("cv")
		if _, err := tx.Exec(`INSERT INTO content_variants(
			id, campaign_id, platform, title, body, model_name, temperature, prompt_version,
			risk_flags_json, utm_json, status, variant_label, experiment_id, created_by,
			approved_by, approved_at, created_at, updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?, '', 'growth-os', '', '', ?, ?)`,
			id, campaignID, platform, d.Title, d.Body, modelName, temp, promptVersion,
			riskJSON, utmJSON, status, label, nowStr, nowStr); err != nil {
			return nil, internalErr("生成内容", err)
		}
		out = append(out, ContentVariant{
			ID: id, CampaignID: campaignID, Platform: platform, Title: d.Title, Body: d.Body,
			ModelName: modelName, PromptVersion: promptVersion, Status: status, VariantLabel: label,
			Temperature: temp, RiskFlags: flags, UTM: utm, CreatedBy: "growth-os", CreatedAt: nowStr,
		})
	}
	if err := tx.Commit(); err != nil {
		return nil, internalErr("生成内容", err)
	}
	return out, nil
}

/* ---------- 读 ---------- */

// ListContent 内容列表；campaignID/status 为空表示不过滤，最多 200 条。
func (s *Service) ListContent(campaignID, status string) ([]ContentVariant, error) {
	return s.listContent(campaignID, status, false)
}

// ListContentDemo 仅供 DEMO 区块使用（id 前缀 demo_）。
func (s *Service) ListContentDemo(campaignID string) ([]ContentVariant, error) {
	return s.listContent(campaignID, "", true)
}

func (s *Service) listContent(campaignID, status string, demo bool) ([]ContentVariant, error) {
	campaignID = strings.TrimSpace(campaignID)
	status = strings.TrimSpace(status)
	if status == "all" {
		status = ""
	}
	q := `SELECT ` + contentColumns + ` FROM content_variants`
	where := []string{}
	args := []any{}
	if campaignID != "" {
		where = append(where, "campaign_id=?")
		args = append(args, campaignID)
	}
	if status != "" {
		where = append(where, "status=?")
		args = append(args, status)
	}
	// 生产列表默认排除 demo_cv_*；只有 DEMO 区块显式请求 demo=true
	if demo {
		where = append(where, "id LIKE 'demo_%'")
	} else {
		where = append(where, "id NOT LIKE 'demo_%'")
	}
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	q += ` ORDER BY created_at DESC, id DESC LIMIT 200`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, internalErr("查询内容", err)
	}
	defer rows.Close()
	out := []ContentVariant{}
	for rows.Next() {
		c, err := scanContent(rows)
		if err != nil {
			return nil, internalErr("查询内容", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, internalErr("查询内容", err)
	}
	return out, nil
}

func (s *Service) getContent(id string) (*ContentVariant, error) {
	c, err := scanContent(s.DB.QueryRow(`SELECT `+contentColumns+` FROM content_variants WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, Err("NOT_FOUND", "内容不存在")
	}
	if err != nil {
		return nil, internalErr("读取内容", err)
	}
	return &c, nil
}

/* ---------- 审批 ---------- */

// ApproveContent 审批内容：draft/pending → approved（写 approved_by/at）；已审批幂等返回。
func (s *Service) ApproveContent(id, actor string) (*ContentVariant, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		actor = "system"
	}
	c, err := s.getContent(id)
	if err != nil {
		return nil, err
	}
	switch c.Status {
	case "approved":
		return c, nil
	case "draft", "pending":
		nowStr := ts(s.now())
		if _, err := s.DB.Exec(`UPDATE content_variants SET status='approved', approved_by=?, approved_at=?, updated_at=? WHERE id=?`,
			actor, nowStr, nowStr, id); err != nil {
			return nil, internalErr("审批内容", err)
		}
		return s.getContent(id)
	default:
		return nil, Err("BAD_REQUEST", "当前状态不可审批："+c.Status)
	}
}

// RejectContent 驳回内容：reason 必填；驳回原因写入 risk_flags_json（schema 无 rejected_reason 列）。
func (s *Service) RejectContent(id, actor, reason string) (*ContentVariant, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, Err("BAD_REQUEST", "驳回原因必填")
	}
	_ = actor // schema 无 rejected_by 列；保留入参供路由审计
	c, err := s.getContent(id)
	if err != nil {
		return nil, err
	}
	if c.Status == "rejected" {
		return c, nil
	}
	flags := append(c.RiskFlags, "reject_reason:"+clipRunes(reason, 120))
	riskJSON, jerr := marshalJSON(flags)
	if jerr != nil {
		return nil, internalErr("驳回内容", jerr)
	}
	if _, err := s.DB.Exec(`UPDATE content_variants SET status='rejected', risk_flags_json=?, updated_at=? WHERE id=?`,
		riskJSON, ts(s.now()), id); err != nil {
		return nil, internalErr("驳回内容", err)
	}
	return s.getContent(id)
}

/* ---------- compliance lint ---------- */

// hasUnsubscribe 判断邮件是否带可执行的退订说明（链接/占位/明确回复方式），
// 仅出现「退订」二字（例如「没有退订入口」）不算。
func hasUnsubscribe(text string) bool {
	lower := strings.ToLower(text)
	if strings.Contains(lower, "unsubscribe") || strings.Contains(text, "{{") {
		return true
	}
	for _, marker := range []string{"退订：", "退订:", "退订请", "回复退订", "退订链接：", "退订链接:"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

// lintContent 合规检查：违规承诺 / email 缺退订 / 编造薪资数字。
// 命中即返回 flags（调用方置 status=pending，人工必审）。
func lintContent(platform, title, body string) []string {
	text := title + "\n" + body
	lower := strings.ToLower(text)
	flags := []string{}
	seen := map[string]bool{}
	add := func(f string) {
		if f == "" || seen[f] {
			return
		}
		seen[f] = true
		flags = append(flags, f)
	}

	for _, phrase := range []string{"保证", "保offer", "保 offer", "包就业", "一定能拿", "内推保过"} {
		if strings.Contains(lower, strings.ToLower(phrase)) {
			add("forbidden_claim:" + phrase)
		}
	}
	if platform == "email" && !hasUnsubscribe(text) {
		add("missing_unsubscribe")
	}
	// 不编造真实薪资/案例数字：出现「月薪/年薪/… + 数字」或「offer 率 + 百分比」即标记。
	salaryRe := regexp.MustCompile(`(月薪|年薪|薪资|工资|起薪|总包|package)[^。\n；;]{0,12}\d`)
	rateRe := regexp.MustCompile(`(offer\s*率|录取率|转化率)[^。\n；;]{0,8}\d+\s*%`)
	if salaryRe.MatchString(lower) || rateRe.MatchString(lower) {
		add("fabricated_metric")
	}
	return flags
}

/* ---------- 模板（平台差异化；只用〔〕占位，绝不编造案例/薪资） ---------- */

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return strings.TrimSpace(v)
}

func buildUTM(platform, campaignID, label string) map[string]string {
	medium := "social"
	if platform == "email" {
		medium = "email"
	}
	campaign := campaignID
	if campaign == "" {
		campaign = "organic"
	}
	return map[string]string{
		"utm_source":   platform,
		"utm_medium":   medium,
		"utm_campaign": campaign,
		"utm_content":  "variant_" + label,
	}
}

// templateDrafts 平台差异化离线模板。
func templateDrafts(b ContentBrief, platform string, n int) []contentDraft {
	goal := orDefault(b.Goal, "〔目标〕")
	audience := orDefault(b.Audience, "〔目标人群〕")
	brief := orDefault(b.Brief, "〔内容主题〕")
	meta := fmt.Sprintf("目标：%s｜受众：%s｜主题：%s", goal, audience, brief)

	out := make([]contentDraft, 0, n)
	for i := 0; i < n; i++ {
		var d contentDraft
		switch platform {
		case "x":
			hooks := []string{
				"〔目标人群〕实习时间线：先把这 3 件事排进本周",
				"简历改完别急着投：先检查这 3 条",
				"〔岗位〕方向的实习推进清单（可直接照做）",
			}
			d.Title = hooks[i%len(hooks)]
			d.Body = fmt.Sprintf("1/ 先定时间线：〔行业/岗位〕的投递窗口通常在〔月份〕前后，倒排本周动作。\n"+
				"2/ 简历改成「动作 + 结果 + 数据」的 brag 写法，数据只用你自己的〔真实数据〕。\n"+
				"3/ 每投 10 份留 30 分钟复盘：拒信原因归到「经历不匹配 / 表达不清 / 时机不对」。\n\n"+
				"主题：%s\n"+
				"想要时间线模板？评论区留「时间线」。", brief)
			if i%2 == 1 {
				d.Body += "\n\n（这条是 thread 的第 1 条，后续每条只讲一个动作。）"
			}
		case "reddit":
			titles := []string{
				"在〔学校〕准备〔岗位〕实习时踩过的 3 个坑（长文，无推广）",
				"写给〔年级〕同学：实习时间线怎么倒排（经验帖）",
				"简历 before/after 我改了什么：3 个可复用检查项",
			}
			d.Title = titles[i%len(titles)]
			d.Body = fmt.Sprintf("背景：〔学校/专业/年级〕，目标是〔岗位方向〕。这篇只讲方法，无推广、不带链接、不卖课。\n\n"+
				"1. 时间线：先查〔行业〕的投递窗口，再倒排简历与项目准备。\n"+
				"2. 简历：每条经历写成「动作 + 结果 + 你负责的部分」，数字用〔真实数据〕。\n"+
				"3. 复盘：把拒信原因分三类，下一轮只改最影响转化的那一类。\n\n"+
				"关于数据：本文不写具体薪资，也不引用他人案例；请以你拿到的〔真实条件〕为准。\n\n"+
				"发帖前请先读 r/〔subreddit〕 规则，必要时联系 mod。\n\n"+
				"想讨论：%s", brief)
		case "email":
			subjects := []string{
				"〔名字〕，本周的〔主题〕清单已整理好",
				"3 分钟看完：〔岗位〕实习推进清单",
				"你订阅的〔主题〕更新了（含退订入口）",
			}
			d.Title = subjects[i%len(subjects)]
			d.Body = fmt.Sprintf("Preheader：3 分钟看完，直接照着做。\n\n"+
				"Hi 〔名字〕：\n\n这是你订阅的〔主题〕。本周先做三件事：\n"+
				"1. 查清〔行业/岗位〕的投递窗口；\n"+
				"2. 用 brag 写法改一条简历经历（数据用〔真实数据〕）；\n"+
				"3. 留 30 分钟复盘上一轮投递。\n\n"+
				"完整清单：〔链接占位〕\n\n"+
				"本邮件主题：%s\n\n"+
				"——\n你收到这封邮件，是因为你在 NotetoOffer 勾选了实习提醒。\n"+
				"退订：{{unsubscribe_url}}\n\n"+
				"（本邮件不含任何就业或薪资承诺，数据以你自己的〔真实情况〕为准。）", brief)
		case "tiktok":
			hooks := []string{
				"〔岗位〕实习时间线｜15 秒讲清楚",
				"简历这 3 行不改，投了也白投",
				"〔年级〕同学现在最该做的 3 件事",
			}
			d.Title = hooks[i%len(hooks)]
			d.Body = fmt.Sprintf("【0-2s】钩子：〔人群痛点〕\n镜头：手机拍简历屏幕（遮挡个人信息）\n\n"+
				"【2-6s】口播：先看截止时间，再看简历结构。\n字幕：1 时间线 / 2 brag 写法 / 3 复盘\n\n"+
				"【6-12s】镜头：手写便签特写\n口播：每条经历只写「动作 + 结果 + 你负责的部分」。\n\n"+
				"【12-15s】结尾：评论区留「时间线」，我发模板。\n\n"+
				"Caption：%s\n#实习 #求职 〔行业标签〕", brief)
		case "linkedin":
			d.Title = "关于〔主题〕，我们整理了 3 条可执行建议"
			d.Body = fmt.Sprintf("最近和〔校园伙伴/同学〕聊到〔主题〕，整理了 3 条建议：\n\n"+
				"1. 先对齐时间线：〔行业〕的招聘窗口比想象中早。\n"+
				"2. 把「参与」改写成「负责 + 结果」，数字用〔真实数据〕。\n"+
				"3. 每轮投递后做一次结构化复盘。\n\n"+
				"如果你在〔学校〕负责〔社团/职业发展〕，欢迎留言交流。\n\n"+
				"主题：%s", brief)
		case "instagram":
			d.Title = "〔主题〕｜3 步清单"
			d.Body = fmt.Sprintf("〔人群〕看过来 👀\n\n"+
				"1️⃣ 查时间线：〔行业/岗位〕投递窗口\n"+
				"2️⃣ 改一条经历：动作 + 结果 + 数据\n"+
				"3️⃣ 投完复盘：只改最影响转化的一项\n\n"+
				"保存这条，本周照着做。\n\n"+
				"主题：%s\n#实习 #校园 #求职 〔标签〕", brief)
		default:
			d.Title = "〔主题〕"
			d.Body = meta
		}
		out = append(out, d)
	}
	return out
}
