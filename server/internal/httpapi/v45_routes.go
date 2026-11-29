// v45_routes.go — v4.5 路由组（MASTER-42 04 §4.2 新增端点全量）。
//
// /api/captures 族（随记 CRUD + retry；灰度 capture_enabled=false → NOT_FOUND）
// /api/timeline（读时聚合唯一口——04 §6.4）
// /api/directions（方向 CRUD + 聚合 + 转正；SSOT §6.3）
// /api/me/export/captures | /api/me/export/all（信任契约：原文逐字——04 §6.6）
// DELETE /api/me（账号删除级联——04 §10；Apple 5.1.1(v)）
// /api/me/offer（offer 申报：冲刺归档 + 认证卡数据 + timeline 里程碑）
// /api/growth/radar（v4.5 只落状态存储位——04 §4.2）
package httpapi

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/directions"
	"pivotpath/server/internal/store"
)

func (s *Server) routesV45() {
	m := s.mux
	m.HandleFunc("POST /api/captures", s.requireAuthOrDevice(s.handleCaptureCreate))
	m.HandleFunc("GET /api/captures/{id}", s.requireAuthOrDevice(s.handleCaptureGet))
	m.HandleFunc("PUT /api/captures/{id}", s.requireAuthOrDevice(s.handleCapturePut))
	m.HandleFunc("DELETE /api/captures/{id}", s.requireAuthOrDevice(s.handleCaptureDelete))
	m.HandleFunc("POST /api/captures/{id}/retry", s.requireAuthOrDevice(s.handleCaptureRetry))
	m.HandleFunc("GET /api/timeline", s.requireAuthOrDevice(s.handleTimeline))
	m.HandleFunc("GET /api/directions", s.requireAuthOrDevice(s.handleDirectionsList))
	m.HandleFunc("POST /api/directions", s.requireAuthOrDevice(s.handleDirectionsCreate))
	m.HandleFunc("GET /api/directions/{id}", s.requireAuthOrDevice(s.handleDirectionsDetail))
	m.HandleFunc("POST /api/directions/{id}", s.requireAuthOrDevice(s.handleDirectionsPromote))
	// v9.15.2：标题含 "/" 时路径会被 Go 解码成多段 → 404；提供 body 传 title 的稳定入口。
	m.HandleFunc("POST /api/directions/promote", s.requireAuthOrDevice(s.handleDirectionsPromote))
	m.HandleFunc("POST /api/directions/{id}/versions", s.requireAuthOrDevice(s.handleDirectionNewVersion))
	m.HandleFunc("GET /api/me/export/captures", s.requireAuthOrDevice(s.handleExportCaptures))
	m.HandleFunc("GET /api/me/export/all", s.requireAuthOrDevice(s.handleExportAll))
	m.HandleFunc("DELETE /api/me", s.requireAuthOrDevice(s.handleDeleteMe))
	m.HandleFunc("POST /api/me/offer", s.requireAuthOrDevice(s.handleOfferReport))
	m.HandleFunc("GET /api/growth/radar", s.requireAuthOrDevice(s.handleRadar))
}

func writeV45Err(w http.ResponseWriter, err error) {
	if d, ok := err.(*v45Err); ok {
		writeDomainErr(w, d.Code, d.Msg)
		return
	}
	if d, ok := err.(*directions.DErr); ok { // v4.5：directions 域错误（DIRECTION_QUOTA / NOT_FOUND）
		writeDomainErr(w, d.Code, d.Msg)
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了")
}

type v45Err struct{ Code, Msg string }

func (e *v45Err) Error() string { return e.Code + ": " + e.Msg }

/* ---------- 随记 captures（唯一用户写口 = 录音页「记下了」——06 §5.5） ---------- */

const captureSubmitInterval = 3 * time.Second

type captureRateLimiter struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func newCaptureRateLimiter() *captureRateLimiter {
	return &captureRateLimiter{last: make(map[string]time.Time)}
}

// allow 为同一账号串行化 3s 防刷判断，并顺手清理过期账号，避免长期运行时 map 无界增长。
func (l *captureRateLimiter) allow(accountID string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	for id, last := range l.last {
		if now.Sub(last) >= captureSubmitInterval {
			delete(l.last, id)
		}
	}
	if last, ok := l.last[accountID]; ok && now.Sub(last) < captureSubmitInterval {
		return false
	}
	l.last[accountID] = now
	return true
}

var captureLimiter = newCaptureRateLimiter()

func (s *Server) captureEnabled() bool { return s.Cfg.Server().DeepDig.Capture.CaptureEnabled }

func (s *Server) handleCaptureCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if !s.captureEnabled() {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "NOT_FOUND")
		return
	}
	var req struct {
		TranscriptText string `json:"transcript_text"`
		OccurredAt     string `json:"occurred_at"`
		Origin         string `json:"origin"`
		OriginRef      string `json:"origin_ref"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.TranscriptText) == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少 transcript_text 或请求体不合法")
		return
	}
	if n := len([]rune(req.TranscriptText)); n > 2000 {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "一条随记最多 2000 字——说短一点，多记几条")
		return
	}
	// 3s 防刷（04 §4.2）；限流器内部加锁，避免并发请求读写共享 map 产生 data race。
	if !captureLimiter.allow(acc.ID, time.Now()) {
		WriteErr(w, http.StatusTooManyRequests, "RATE_LIMITED", "记太快了——歇一秒再说")
		return
	}
	if req.Origin == "" {
		req.Origin = "capture"
	}
	// v4.5.0 QA2（F-B04/D09）：origin/origin_ref 透传落库（interview_harvest 等来源可辨——原模板漏传）。
	we, dup, err := s.Store.InsertWorkEvent(acc.ID, req.TranscriptText, req.OccurredAt, req.Origin, req.OriginRef)
	if err != nil {
		writeV45Err(w, &v45Err{"INTERNAL", err.Error()})
		return
	}
	if we == nil {
		writeV45Err(w, &v45Err{"INTERNAL", "随记已保存但读取失败"})
		return
	}
	// r53：S34 已退役，新随记不再入整理队列；教练内容走 /api/brag/{note_id}/coach。
	s.maybeAutoDigest(acc.ID)
	WriteJSON(w, http.StatusOK, map[string]any{"capture": we, "reused": dup})
}

func (s *Server) handleCaptureGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if !s.captureEnabled() {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "NOT_FOUND")
		return
	}
	we, err := s.Store.GetWorkEvent(acc.ID, r.PathValue("id"))
	if err != nil {
		writeV45Err(w, &v45Err{"INTERNAL", err.Error()})
		return
	}
	if we == nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "这条记录不存在")
		return
	}
	r53AttachCoachText(s, acc.ID, we)
	WriteJSON(w, http.StatusOK, we)
}

// r53AttachCoachText 详情页展示最新教练版；transcript_text 保持原文（导出/信任契约不变）。
func r53AttachCoachText(s *Server, accountID string, we *store.WorkEvent) {
	if s == nil || s.Store == nil || we == nil {
		return
	}
	var txt string
	_ = s.Store.DB.QueryRow(`SELECT COALESCE(edited_text,'') FROM brag_coach_versions
		WHERE note_id=? AND account_id=? AND edited_text<>'' AND status='done'
		ORDER BY created_at DESC, version DESC LIMIT 1`, we.ID, accountID).Scan(&txt)
	we.CoachText = strings.TrimSpace(txt)
	if we.CoachText != "" {
		we.DisplayText = we.CoachText
	} else {
		we.DisplayText = we.TranscriptText
	}
}

// handleCapturePut 编辑（transcript_text / occurred_at）→ 重新入整理队列（dedup_hash 重算——04 §4.2）。
func (s *Server) handleCapturePut(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if !s.captureEnabled() {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "NOT_FOUND")
		return
	}
	var req struct {
		TranscriptText string `json:"transcript_text"`
		OccurredAt     string `json:"occurred_at"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.TranscriptText) == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少 transcript_text")
		return
	}
	if n := len([]rune(req.TranscriptText)); n > 2000 {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "一条随记最多 2000 字——说短一点，多记几条")
		return
	}
	we, err := s.Store.UpdateWorkEvent(acc.ID, r.PathValue("id"), req.TranscriptText, req.OccurredAt)
	if err != nil {
		writeV45Err(w, &v45Err{"NOT_FOUND", "这条记录不存在"})
		return
	}
	// r53：S34 退役，编辑后不再入整理队列。
	WriteJSON(w, http.StatusOK, we)
}

// handleCaptureDelete 软删 + 级联软删 source=capture 的 career_facts（同事务——04 §6.8）。
// 响应不含级联概念（A1 口径）。
func (s *Server) handleCaptureDelete(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if !s.captureEnabled() {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "NOT_FOUND")
		return
	}
	if err := s.Store.SoftDeleteWorkEvent(acc.ID, r.PathValue("id")); err != nil {
		writeV45Err(w, &v45Err{"INTERNAL", err.Error()})
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// handleCaptureRetry 手动重试整理（「待整理」徽标入口——幂等）。
func (s *Server) handleCaptureRetry(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if !s.captureEnabled() {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "NOT_FOUND")
		return
	}
	we, err := s.Store.GetWorkEvent(acc.ID, r.PathValue("id"))
	if err != nil || we == nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "这条记录不存在")
		return
	}
	// r53：S34 退役，旧重试入口保留但不再入队。
	WriteJSON(w, http.StatusOK, map[string]any{"queued": false, "retired": true, "code": "S34_RETIRED"})
}

/* ---------- timeline（读时聚合唯一口——开始页 limit=7，二级页分页） ---------- */

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	cursor := r.URL.Query().Get("cursor")
	limit := 7
	if v := r.URL.Query().Get("limit"); v != "" {
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil && n > 0 && n <= 50 {
			limit = n
		}
	}
	// 复合游标解析（"at|id"——v4.5.0 QA2 F-B06；纯 at 旧格式仍兼容：id 位空）
	cursorAt, cursorID := cursor, ""
	if i := strings.LastIndex(cursor, "|"); i >= 0 {
		cursorAt, cursorID = cursor[:i], cursor[i+1:]
	}
	if cursorAt == "" {
		cursorAt = time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339) // 首页：从现在往回
	}
	events, next, err := s.Store.TimelinePage(acc.ID, cursorAt, cursorID, limit)
	if err != nil {
		writeV45Err(w, &v45Err{"INTERNAL", err.Error()})
		return
	}
	// r89：capture 行标注「已问过教练」（brag_coach_versions 按 note_id 批量存在性）。
	if ask := captureCoachAsked(s.Store.DB, acc.ID, events); len(ask) > 0 {
		for i := range events {
			if events[i].Kind == "capture" && ask[events[i].ID] {
				events[i].HasCoach = true
			}
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"events": events, "next_cursor": next})
}

// captureCoachAsked 批量查 capture note 是否已有教练版本（r89）。
func captureCoachAsked(db *sql.DB, accountID string, events []store.TimelineEvent) map[string]bool {
	ids := make([]string, 0, len(events))
	for _, e := range events {
		if e.Kind == "capture" {
			ids = append(ids, e.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	q := `SELECT DISTINCT note_id FROM brag_coach_versions WHERE account_id=? AND note_id IN (` +
		strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `)`
	args := make([]any, 0, len(ids)+1)
	args = append(args, accountID)
	for _, id := range ids {
		args = append(args, id)
	}
	asked := map[string]bool{}
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			asked[n] = true
		}
	}
	return asked
}

/* ---------- 方向 directions（SSOT 聚合唯一口——04 §6.3） ---------- */

func (s *Server) handleDirectionsList(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	list, err := s.Directions.List(acc.ID)
	if err != nil {
		writeV45Err(w, err)
		return
	}
	if list == nil {
		list = []directions.ListItem{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"directions": list})
}

func (s *Server) handleDirectionsCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Title      string `json:"title"`
		RoleFamily string `json:"role_family"`
		JDText     string `json:"jd_text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	v, err := s.Directions.Create(acc.ID, s.tier(acc.ID), req.Title, req.RoleFamily, req.JDText)
	if err != nil {
		writeV45Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleDirectionsDetail(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.Directions.Detail(acc.ID, r.PathValue("id"))
	if err != nil {
		writeV45Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

// handleDirectionsPromote 推荐转正（direction_cards → directions；origin=dig_card）。
func (s *Server) handleDirectionsPromote(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		CardID     string `json:"card_id"`
		Title      string `json:"title"`
		RoleFamily string `json:"role_family"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Title == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少 title")
		return
	}
	v, err := s.Directions.PromoteFromCard(acc.ID, s.tier(acc.ID), req.CardID, req.Title, req.RoleFamily)
	if err != nil {
		writeV45Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

// handleDirectionNewVersion 新建版本（版本详情「新建版本」按钮 → 同一生成链路）。
func (s *Server) handleDirectionNewVersion(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	d, err := s.Store.GetDirection(acc.ID, r.PathValue("id"))
	if err != nil || d == nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "方向不存在")
		return
	}
	var req struct {
		JDText string `json:"jd_text"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	jobID, err := s.Directions.GenerateVersion(acc.ID, d.ID, d.Title, req.JDText)
	if err != nil {
		writeV45Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"job_id": jobID, "state": "running"})
}

/* ---------- 信任红线：导出（原文逐字，不经聚合——04 §6.6）与删除账号（04 §10） ---------- */

// handleExportCaptures 随记原文逐字导出（导出契约 = 原文；富化层不导出——06 §4.2）。
func (s *Server) handleExportCaptures(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	list, err := s.Store.ListWorkEventsExport(acc.ID)
	if err != nil {
		writeV45Err(w, &v45Err{"INTERNAL", err.Error()})
		return
	}
	if list == nil {
		list = []store.WorkEvent{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"captures": list, "count": len(list)})
}

// handleExportAll 全部数据导出：简历版本全文 + 随记原文（不含富化层——置信度/证据链/投影映射）。
func (s *Server) handleExportAll(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	captures, err := s.Store.ListWorkEventsExport(acc.ID)
	if err != nil {
		writeV45Err(w, &v45Err{"INTERNAL", err.Error()})
		return
	}
	if captures == nil {
		captures = []store.WorkEvent{}
	}
	versions := []map[string]any{}
	rows, err := s.Store.DB.Query(`SELECT id, source, full_text, created_at FROM resume_history WHERE account_id=? ORDER BY created_at`, acc.ID)
	if err != nil {
		writeV45Err(w, &v45Err{"INTERNAL", err.Error()})
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, source, full, created string
		if err := rows.Scan(&id, &source, &full, &created); err != nil {
			writeV45Err(w, &v45Err{"INTERNAL", err.Error()})
			return
		}
		versions = append(versions, map[string]any{"id": id, "source": source, "full_text": full, "created_at": created})
	}
	if err := rows.Err(); err != nil {
		writeV45Err(w, &v45Err{"INTERNAL", err.Error()})
		return
	}
	if versions == nil {
		versions = []map[string]any{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"captures": captures, "resume_versions": versions,
		"note": "导出内容 = 你看到的原文（随记逐字 + 简历全文）；整理摘要与置信度等服务端辅助数据不在此列"})
}

// handleDeleteMe 删号（二次确认在客户端；服务端单事务级联全删——04 §10）。
func (s *Server) handleDeleteMe(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if err := s.Store.DeleteAccountCascade(acc.ID); err != nil {
		log.Printf("[v45] DELETE /api/me cascade err: %v", err) // 诊断（级联清单任何表错可追）
		writeV45Err(w, &v45Err{"INTERNAL", "删除未完成，请稍后再试"})
		return
	}
	// r70 上架合规：删除留痕只写账号 id + 时间，不写邮箱/姓名/简历等个人信息。
	s.auditAccountDeletion(acc.ID)
	WriteJSON(w, http.StatusOK, map[string]any{
		"deleted":               true,
		"backup_retention_days": 30,
		"note":                  "Account data deleted from the production service; encrypted backups are purged within 30 days.",
	})
}

// auditAccountDeletion 账号自助删除审计：admin_audit 行只有 account id + action + 时间。
// 删除已经提交；审计失败只记日志，不能让客户端误以为删除未完成。
func (s *Server) auditAccountDeletion(accountID string) {
	if s == nil || s.Store == nil || s.Store.DB == nil {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.Store.DB.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, "account-self", "account_delete", accountID, "", "", now); err != nil {
		log.Printf("[v45] account_delete audit err account=%s: %v", accountID, err)
	}
}

/* ---------- offer 申报（冲刺归档 + 认证卡数据 + timeline 里程碑——02 §3.5） ---------- */

func (s *Server) handleOfferReport(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		DirectionID string `json:"direction_id"`
		Company     string `json:"company"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.DirectionID == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "选一个方向，报个好消息")
		return
	}
	d, err := s.Store.GetDirection(acc.ID, req.DirectionID)
	if err != nil || d == nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "方向不存在")
		return
	}
	// 冲刺归档（有 active sprint 时）+ timeline 里程碑（sprints archived → milestone 事件源）
	if sp, _ := s.Store.ActiveSprint(acc.ID); sp != nil {
		_ = s.Store.ArchiveSprint(acc.ID, sp.ID)
	}
	card := map[string]any{
		"direction":   d.Title,
		"company":     req.Company,
		"reported_at": time.Now().UTC().Format(time.RFC3339),
		"signature":   "NoteToOffer — You speak ten seconds; we keep your career.",
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "cert_card": card})
}

/* ---------- 雷达状态位（v4.5 只落存储位不出卡——04 §4.2） ---------- */

func (s *Server) handleRadar(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	// 状态读口（account 级 JSON：每 role_family 上次提示时间戳、开关位——v4.5.x 出卡消费）
	states := map[string]any{"enabled": s.Cfg.Server().DeepDig.Capture.RadarEnabled, "hints": map[string]string{}}
	// v4.5 Wave C 遗留收口（P-50）：sprint 字段下发——「我的」页冲刺包剩余行
	// 「冲刺进行中 · 剩 N 天」数据源（GrowthRadarBox.sprint 可选解码，旧客户端零影响）。
	if sp, err := s.Store.ActiveSprint(acc.ID); err == nil && sp != nil {
		states["sprint"] = sp
	}
	WriteJSON(w, http.StatusOK, states)
}
