package growthos

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

/* ---------- DTO ---------- */

// ThreadInput 收件箱线程写入入参。
type ThreadInput struct {
	Channel   string `json:"channel"`
	FromEmail string `json:"from_email"`
	Subject   string `json:"subject"`
	Body      string `json:"body"`
}

// ThreadMessage 线程消息。
type ThreadMessage struct {
	ID        string `json:"id"`
	Direction string `json:"direction"`
	Body      string `json:"body"`
	Draft     string `json:"draft"`
	SentBy    string `json:"sent_by"`
	CreatedAt string `json:"created_at"`
	Auto      bool   `json:"auto"`
}

// Thread 收件箱线程。
type Thread struct {
	ID            string          `json:"id"`
	Channel       string          `json:"channel"`
	FromEmail     string          `json:"from_email"`
	Subject       string          `json:"subject"`
	Intent        string          `json:"intent"`
	Status        string          `json:"status"`
	Priority      string          `json:"priority"`
	SLADueAt      string          `json:"sla_due_at"`
	LastMessageAt string          `json:"last_message_at"`
	CreatedAt     string          `json:"created_at"`
	Messages      []ThreadMessage `json:"messages"`
}

const threadColumns = `id, channel, from_email, subject, intent, status, priority, sla_due_at, last_message_at, created_at`

func scanThread(sc rowScanner) (Thread, error) {
	var t Thread
	err := sc.Scan(&t.ID, &t.Channel, &t.FromEmail, &t.Subject, &t.Intent, &t.Status,
		&t.Priority, &t.SLADueAt, &t.LastMessageAt, &t.CreatedAt)
	if err != nil {
		return Thread{}, err
	}
	t.Messages = []ThreadMessage{}
	return t, nil
}

/* ---------- 意图分类 ---------- */

// classifyIntent 关键词意图分类（高风险的 legal/refund 优先）。
func classifyIntent(text string) string {
	t := strings.ToLower(text)
	has := func(words []string) bool {
		for _, w := range words {
			if strings.Contains(t, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has([]string{"律师", "起诉", "诉讼", "侵权", "隐私", "gdpr", "legal", "lawsuit", "subpoena", "律师函", "合同纠纷"}):
		return "legal"
	case has([]string{"退款", "退钱", "退费", "refund", "chargeback", "取消订单", "取消订阅"}):
		return "refund"
	case has([]string{"中奖", "代发", "群发", "博彩", "casino", "刷单", "click here", "seo 优化", "推广服务"}):
		return "spam"
	case has([]string{"媒体", "采访", "报道", "press", "journalist", "media", "专访"}):
		return "press"
	case has([]string{"学校", "校园", "社团", "学院", "老师", "教授", "university", "campus", "crew", "校园大使"}):
		return "school"
	case has([]string{"价格", "收费", "购买", "订阅", "套餐", "报价", "销售", "price", "pricing", "demo", "invoice"}):
		return "sales"
	default:
		return "support"
	}
}

func intentPriority(intent string) string {
	switch intent {
	case "legal", "refund":
		return "high"
	case "spam":
		return "low"
	default:
		return "normal"
	}
}

func slaHours(priority string) int {
	switch priority {
	case "high":
		return 4
	case "low":
		return 72
	default:
		return 24
	}
}

/* ---------- 写 ---------- */

// CreateThread 创建收件线程：关键词分类意图 + 优先级 + SLA，并落 inbound 消息。
func (s *Service) CreateThread(in ThreadInput) (*Thread, error) {
	channel := strings.ToLower(strings.TrimSpace(in.Channel))
	if channel == "" {
		channel = "email"
	}
	from := strings.TrimSpace(in.FromEmail)
	if from != "" && !validEmail(from) {
		return nil, Err("BAD_REQUEST", "from_email 格式不合法")
	}
	if channel == "email" && from == "" {
		return nil, Err("BAD_REQUEST", "email 渠道 from_email 必填")
	}
	subject := strings.TrimSpace(in.Subject)
	body := strings.TrimSpace(in.Body)
	if subject == "" && body == "" {
		return nil, Err("BAD_REQUEST", "subject 与 body 至少填一项")
	}
	intent := classifyIntent(subject + "\n" + body)
	priority := intentPriority(intent)
	now := s.now()
	nowStr := ts(now)
	sla := ts(now.Add(time.Duration(slaHours(priority)) * time.Hour))
	id := newID("th")

	tx, err := s.DB.Begin()
	if err != nil {
		return nil, internalErr("创建线程", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO inbox_threads(
		id, channel, from_email, subject, intent, status, priority, sla_due_at, last_message_at, created_at)
		VALUES(?,?,?,?,?, 'open', ?,?,?,?)`,
		id, channel, from, subject, intent, priority, sla, nowStr, nowStr); err != nil {
		return nil, internalErr("创建线程", err)
	}
	if body != "" {
		if _, err := tx.Exec(`INSERT INTO inbox_messages(id, thread_id, direction, body, draft, sent_by, auto, created_at)
			VALUES(?,?, 'in', ?, '', '', 0, ?)`, newID("msg"), id, body, nowStr); err != nil {
			return nil, internalErr("创建线程", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, internalErr("创建线程", err)
	}
	return s.GetThread(id)
}

// Reply 人工回复：落 outbound message（auto=0）；refund/legal 必须有 actor，绝不自动承诺。
func (s *Service) Reply(id, body, actor string) (*Thread, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return nil, Err("BAD_REQUEST", "回复内容必填")
	}
	th, err := s.GetThread(id)
	if err != nil {
		return nil, err
	}
	actor = strings.TrimSpace(actor)
	if (th.Intent == "refund" || th.Intent == "legal") && actor == "" {
		return nil, Err("COMPLIANCE_BLOCKED", "高风险意图（"+th.Intent+"）必须由人工具名回复")
	}
	sentBy := actor
	if sentBy == "" {
		sentBy = "system"
	}
	now := s.now()
	nowStr := ts(now)
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, internalErr("回复", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO inbox_messages(id, thread_id, direction, body, draft, sent_by, auto, created_at)
		VALUES(?,?, 'out', ?, '', ?, 0, ?)`, newID("msg"), th.ID, body, sentBy, nowStr); err != nil {
		return nil, internalErr("回复", err)
	}
	if _, err := tx.Exec(`UPDATE inbox_threads SET status='replied', last_message_at=? WHERE id=?`, nowStr, th.ID); err != nil {
		return nil, internalErr("回复", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, internalErr("回复", err)
	}
	return s.GetThread(th.ID)
}

// DraftReply 生成回复草稿：优先 LLM（slot G2），失败回落规则模板；写 direction=draft 消息。
func (s *Service) DraftReply(ctx context.Context, id string) (string, error) {
	th, err := s.GetThread(id)
	if err != nil {
		return "", err
	}
	inbound := ""
	_ = s.DB.QueryRow(`SELECT body FROM inbox_messages WHERE thread_id=? AND direction='in'
		ORDER BY created_at DESC, id DESC LIMIT 1`, th.ID).Scan(&inbound)
	if strings.TrimSpace(inbound) == "" {
		inbound = th.Subject
	}

	reply := ""
	if s.LLM != nil {
		vars := map[string]string{
			"channel":    th.Channel,
			"from_email": th.FromEmail,
			"subject":    th.Subject,
			"intent":     th.Intent,
			"message":    clipRunes(inbound, 2000),
		}
		var out struct {
			Reply string `json:"reply"`
			Body  string `json:"body"`
			Draft string `json:"draft"`
			Text  string `json:"text"`
		}
		if err := s.LLM.CompleteJSON(withCtx(ctx), "", "G2", vars, &out); err == nil {
			for _, cand := range []string{out.Reply, out.Body, out.Draft, out.Text} {
				if strings.TrimSpace(cand) != "" {
					reply = strings.TrimSpace(cand)
					break
				}
			}
		}
	}
	if reply == "" {
		reply = draftTemplate(th.Intent, *th)
	}

	now := s.now()
	nowStr := ts(now)
	tx, err := s.DB.Begin()
	if err != nil {
		return "", internalErr("生成草稿", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO inbox_messages(id, thread_id, direction, body, draft, sent_by, auto, created_at)
		VALUES(?,?, 'draft', ?, ?, '', 0, ?)`, newID("msg"), th.ID, reply, reply, nowStr); err != nil {
		return "", internalErr("生成草稿", err)
	}
	if _, err := tx.Exec(`UPDATE inbox_threads SET last_message_at=? WHERE id=?`, nowStr, th.ID); err != nil {
		return "", internalErr("生成草稿", err)
	}
	if err := tx.Commit(); err != nil {
		return "", internalErr("生成草稿", err)
	}
	return reply, nil
}

// AutoReply 自动回复：仅 support 且低风险；生成草稿并发送（auto=1）。
func (s *Service) AutoReply(ctx context.Context, id string) (*Thread, error) {
	th, err := s.GetThread(id)
	if err != nil {
		return nil, err
	}
	if th.Intent != "support" {
		return nil, Err("COMPLIANCE_BLOCKED", "仅 support 意图允许自动回复（当前："+th.Intent+"）")
	}
	var autoCount int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM inbox_messages WHERE thread_id=? AND direction='out' AND auto=1`, th.ID).Scan(&autoCount); err != nil {
		return nil, internalErr("自动回复", err)
	}
	if autoCount > 0 {
		return th, nil // 幂等：已自动回复过，不再重复发送
	}
	// 二次低风险扫描：即使意图分类为 support，命中退款/法律/合同等关键词也转人工。
	riskText := strings.ToLower(th.Subject)
	var lastIn string
	_ = s.DB.QueryRow(`SELECT body FROM inbox_messages WHERE thread_id=? AND direction='in' ORDER BY created_at DESC, id DESC LIMIT 1`, th.ID).Scan(&lastIn)
	riskText += "\n" + strings.ToLower(lastIn)
	for _, w := range []string{"退款", "refund", "律师", "legal", "起诉", "诉讼", "合同", "签证", "赔偿", "侵权", "隐私", "gdpr"} {
		if strings.Contains(riskText, w) {
			return nil, Err("COMPLIANCE_BLOCKED", "低风险校验未通过（命中："+w+"），转人工处理")
		}
	}
	reply, err := s.DraftReply(ctx, th.ID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(reply) == "" {
		return nil, Err("INTERNAL", "自动回复草稿为空")
	}
	// 自动发送前再查一遍产物本身：LLM 也可能写出承诺/高风险词。
	replyLower := strings.ToLower(reply)
	for _, w := range []string{"保证", "保offer", "包就业", "一定能拿", "内推保过",
		"退款", "refund", "律师", "legal", "起诉", "诉讼", "合同", "签证"} {
		if strings.Contains(replyLower, strings.ToLower(w)) {
			return nil, Err("COMPLIANCE_BLOCKED", "自动回复内容命中高风险词（"+w+"），已转人工审核")
		}
	}
	now := s.now()
	nowStr := ts(now)
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, internalErr("自动回复", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO inbox_messages(id, thread_id, direction, body, draft, sent_by, auto, created_at)
		VALUES(?,?, 'out', ?, '', 'auto', 1, ?)`, newID("msg"), th.ID, reply, nowStr); err != nil {
		return nil, internalErr("自动回复", err)
	}
	if _, err := tx.Exec(`UPDATE inbox_threads SET status='replied', last_message_at=? WHERE id=?`, nowStr, th.ID); err != nil {
		return nil, internalErr("自动回复", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, internalErr("自动回复", err)
	}
	return s.GetThread(th.ID)
}

/* ---------- 读 ---------- */

// ListThreads 线程列表（含消息）；limit 上限 200。
func (s *Service) ListThreads(status string, limit int) ([]Thread, error) {
	limit = normalizeLimit(limit, 50)
	status = strings.ToLower(strings.TrimSpace(status))
	q := `SELECT ` + threadColumns + ` FROM inbox_threads`
	args := []any{}
	switch status {
	case "", "all":
	case "open":
		q += ` WHERE status='open'`
	default:
		q += ` WHERE status=?`
		args = append(args, status)
	}
	q += ` ORDER BY CASE status WHEN 'open' THEN 0 WHEN 'replied' THEN 1 ELSE 2 END,
		CASE priority WHEN 'high' THEN 0 WHEN 'normal' THEN 1 ELSE 2 END,
		last_message_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, internalErr("查询线程", err)
	}
	out := []Thread{}
	for rows.Next() {
		th, err := scanThread(rows)
		if err != nil {
			rows.Close()
			return nil, internalErr("查询线程", err)
		}
		out = append(out, th)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, internalErr("查询线程", err)
	}
	rows.Close()

	for i := range out {
		msgs, err := s.threadMessages(out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Messages = msgs
	}
	return out, nil
}

// GetThread 线程详情（含全部消息）。
func (s *Service) GetThread(id string) (*Thread, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, Err("BAD_REQUEST", "thread id 必填")
	}
	th, err := scanThread(s.DB.QueryRow(`SELECT `+threadColumns+` FROM inbox_threads WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, Err("NOT_FOUND", "线程不存在")
	}
	if err != nil {
		return nil, internalErr("读取线程", err)
	}
	msgs, err := s.threadMessages(id)
	if err != nil {
		return nil, err
	}
	th.Messages = msgs
	return &th, nil
}

func (s *Service) threadMessages(threadID string) ([]ThreadMessage, error) {
	rows, err := s.DB.Query(`SELECT id, direction, body, draft, sent_by, auto, created_at
		FROM inbox_messages WHERE thread_id=? ORDER BY created_at ASC, rowid ASC LIMIT 200`, threadID)
	if err != nil {
		return nil, internalErr("查询线程消息", err)
	}
	defer rows.Close()
	out := []ThreadMessage{}
	for rows.Next() {
		var m ThreadMessage
		var auto int
		if err := rows.Scan(&m.ID, &m.Direction, &m.Body, &m.Draft, &m.SentBy, &auto, &m.CreatedAt); err != nil {
			return nil, internalErr("查询线程消息", err)
		}
		m.Auto = auto != 0
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, internalErr("查询线程消息", err)
	}
	return out, nil
}

/* ---------- 规则模板 ---------- */

// draftTemplate 规则模板：高风险意图只承诺「转人工核查」，绝不承诺退款/合同/就业/签证。
func draftTemplate(intent string, th Thread) string {
	subject := orDefault(th.Subject, "你的来信")
	switch intent {
	case "support":
		return "你好：\n\n已收到你关于「" + subject + "」的问题。为了尽快定位，麻烦补充：\n" +
			"1. 你使用的设备/浏览器；\n2. 具体操作步骤；\n3. 截图（可遮挡个人信息）。\n\n" +
			"我们会在 1 个工作日内跟进。\n\n——\nNotetoOffer 支持团队"
	case "sales":
		return "你好：\n\n谢谢关注「" + subject + "」。价格、权益与退订规则以官网〔价格页〕为准，我不在邮件里做额外承诺。\n" +
			"如果需要，我可以安排 15 分钟演示，时间由你定。\n\n——\nNotetoOffer 团队"
	case "school":
		return "你好：\n\n收到你关于「" + subject + "」的校园合作意向。能否补充学校、社团/院系、预计参与人数与时间窗口？\n" +
			"我们会在核实后给出可执行的合作方案。\n\n——\nNotetoOffer 校园团队"
	case "press":
		return "你好：\n\n感谢媒体关注「" + subject + "」。采访提纲与品牌素材请发到 press@notetooffer.example，我们会安排对接人。\n\n" +
			"——\nNotetoOffer 品牌团队"
	case "refund":
		return "你好：\n\n已收到你关于「" + subject + "」的退款请求，工单已转交财务/客服专人核查。\n" +
			"请注意：本邮件仅为收件确认，不构成退款承诺；请勿重复提交，后续以人工书面回复为准。\n\n" +
			"——\nNotetoOffer 客服团队"
	case "legal":
		return "你好：\n\n你关于「" + subject + "」的来函已转交合规负责人。请将正式函件发送至 legal@notetooffer.example。\n" +
			"本邮件不构成法律意见，也不构成任何承诺。\n\n——\nNotetoOffer 合规团队"
	case "spam":
		return "（疑似垃圾/群发邮件，建议归档不回复；如为误判请转人工处理。）"
	default:
		return "你好：\n\n已收到你的来信「" + subject + "」，我们会尽快人工跟进。\n\n——\nNotetoOffer 团队"
	}
}
