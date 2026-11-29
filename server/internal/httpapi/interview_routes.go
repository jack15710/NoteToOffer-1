// 面试舱路由组：catalog / sessions CRUD / answer / finish / report / audio 三件套。
package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/interview"
)

func (s *Server) routesInterview() {
	m := s.mux
	// v5.0 FR-50-46：面试报告（免费完整可看；export=entitlement 决定）
	m.HandleFunc("GET /api/interview/report/{id}", s.requireAuthOrDevice(s.handleInterviewReportV50))
	m.HandleFunc("GET /api/interview/quota", s.requireAuthOrDevice(s.handleInterviewQuota))
	m.HandleFunc("GET /api/interview/catalog", s.handleIVCatalog)
	// v3.9.12：面试免费体验场软鉴权（付费墙前动线；付费场的权益在业务层校验）
	// r72：面试简历解耦（粘贴/上传 → 现有解析 → resume_history）。
	s.routesInterviewResumes()
	m.HandleFunc("POST /api/interview/sessions", s.requireAuthOrDevice(s.handleIVCreate))
	m.HandleFunc("GET /api/interview/sessions", s.requireAuthOrDevice(s.handleIVList))
	m.HandleFunc("GET /api/interview/sessions/{sid}", s.requireAuthOrDevice(s.handleIVGet))
	m.HandleFunc("POST /api/interview/sessions/{sid}/answer", s.requireAuthOrDevice(s.handleIVAnswer))
	// r69：面试间心跳（沉默超时兜底：只有 asking 阶段可续命）
	m.HandleFunc("POST /api/interview/sessions/{sid}/heartbeat", s.requireAuthOrDevice(s.handleIVHeartbeat))
	m.HandleFunc("POST /api/interview/sessions/{sid}/answer-audio", s.requireAuthOrDevice(s.handleIVAnswerAudio)) // v3.9：云轨 multipart 音频作答（免 base64 膨胀）
	m.HandleFunc("POST /api/interview/sessions/{sid}/finish", s.requireAuthOrDevice(s.handleIVFinish))
	m.HandleFunc("GET /api/interview/sessions/{sid}/report", s.requireAuthOrDevice(s.handleIVReport))
	m.HandleFunc("DELETE /api/interview/sessions/{sid}", s.requireAuthOrDevice(s.handleIVVoid)) // v3.14.1 FR-D6：未完成场次作废（软删）
	// TTS 三件套：缓存键为内容哈希（不含用户身份），公开只读（与 coldstart /audio/tts 同策略）
	m.HandleFunc("GET /api/interview/audio/{key}", s.handleIVAudio)
	// v3.9.15：端侧实时转写随时上传（留证 + 服务端完成词兜底检测）
	m.HandleFunc("POST /api/interview/sessions/{sid}/partial", s.requireAuthOrDevice(s.handleIVPartial))
	// v3.14.0 FR-A A2：备考卡 CRUD（面试 Tab「备考中」section 数据源）
	m.HandleFunc("GET /api/interview/plans", s.requireAuthOrDevice(s.handlePlansList))
	m.HandleFunc("POST /api/interview/plans", s.requireAuthOrDevice(s.handlePlansCreate))
	m.HandleFunc("PUT /api/interview/plans/{id}", s.requireAuthOrDevice(s.handlePlansUpdate))
	m.HandleFunc("DELETE /api/interview/plans/{id}", s.requireAuthOrDevice(s.handlePlansDelete))
}

// ---------- v3.14.0 FR-A A2：备考卡 CRUD handlers ----------

func (s *Server) handlePlansList(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	plans, err := s.IV.ListPlans(acc.ID)
	if err != nil {
		writeIVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"plans": plans})
}

func (s *Server) handlePlansCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Company     string `json:"company"`
		JDText      string `json:"jd_text"`
		InterviewAt string `json:"interview_at"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法（company / jd_text / interview_at）")
		return
	}
	v, err := s.IV.CreatePlan(acc.ID, req.Company, req.JDText, req.InterviewAt)
	if err != nil {
		writeIVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusCreated, v)
}

func (s *Server) handlePlansUpdate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Status      *string `json:"status"`
		Company     *string `json:"company"`
		JDText      *string `json:"jd_text"`
		InterviewAt *string `json:"interview_at"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	fields := map[string]string{}
	if req.Status != nil {
		fields["status"] = *req.Status
	}
	if req.Company != nil {
		fields["company"] = *req.Company
	}
	if req.JDText != nil {
		fields["jd_text"] = *req.JDText
	}
	if req.InterviewAt != nil {
		fields["interview_at"] = *req.InterviewAt
	}
	v, err := s.IV.UpdatePlan(acc.ID, r.PathValue("id"), fields)
	if err != nil {
		writeIVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handlePlansDelete(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.IV.DeletePlan(acc.ID, r.PathValue("id"))
	if err != nil {
		writeIVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

// ivDoneWords 完成词兜底（与 iOS FlowEngine.closeNowRe 同源子集；服务端命中只做记录，
// 判停主责在端侧（零延迟）——此处 done:true 供后台观察与留证）。
var ivDoneWords = []string{
	"说完了", "答完了", "讲完了", "介绍完了", "回答完毕", "答题完毕",
	"我已经说完了", "我已经答完了", "以上就是", "就这些了", "没别的了",
}

// handleIVPartial 端侧 ASR partial 实时上传：upsert interview_partials + 完成词检测。
// fire-and-forget 语义（App 端 2s 节流上报）：失败不打扰判停主链路。
func (s *Server) handleIVPartial(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	sid := r.PathValue("sid")
	if _, err := s.IV.Get(acc.ID, sid); err != nil {
		writeIVErr(w, err)
		return
	}
	var req struct {
		Qid  string `json:"qid"`
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	req.Qid = clampRunes(req.Qid, 64)
	req.Text = clampRunes(req.Text, 2000)
	// r72：只有真实用户输入（partial 非空且非面试官回声）才刷新 last_activity。
	if !s.IV.IsLikelyEchoInput(acc.ID, sid, req.Text) {
		_ = s.IV.TouchUserInput(acc.ID, sid)
	}
	done := false
	for _, kw := range ivDoneWords {
		if strings.Contains(req.Text, kw) {
			done = true
			break
		}
	}
	now := time.Now().Format(time.RFC3339)
	if _, err := s.Store.DB.Exec(`INSERT INTO interview_partials(sid, qid, text, done_hit, updated_at)
                VALUES(?,?,?,?,?)
                ON CONFLICT(sid, qid) DO UPDATE SET text=excluded.text, done_hit=CASE WHEN excluded.done_hit > interview_partials.done_hit THEN excluded.done_hit ELSE interview_partials.done_hit END, updated_at=excluded.updated_at`,
		sid, req.Qid, req.Text, boolInt(done), now); err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "字幕留证失败")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "done": done})
}

func writeIVErr(w http.ResponseWriter, err error) {
	if code, msg, ok := interview.AsErr(err); ok {
		writeDomainErr(w, code, msg)
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了")
}

func (s *Server) handleIVCatalog(w http.ResponseWriter, r *http.Request) {
	s.Cfg.MaybeReload()
	WriteJSON(w, http.StatusOK, s.IV.Catalog())
}

func (s *Server) handleIVCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req interview.CreateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	s.clampCreateReq(&req) // v3.9.5：JD/键位字段截断（防滥用）
	v, err := s.IV.Create(acc.ID, s.tier(acc.ID), req)
	if err != nil {
		writeIVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

// clampCreateReq v3.9.5：建场入参截断（JD 主限；其余键位字段兑底防长串注入）
func (s *Server) clampCreateReq(req *interview.CreateRequest) {
	ic := s.inputClamp()
	req.JDText = clampRunes(req.JDText, ic.jd)
	req.Mode = clampRunes(req.Mode, 32)
	req.Type = clampRunes(req.Type, 32)
	req.SceneKey = clampRunes(req.SceneKey, 64)
	req.PersonaKey = clampRunes(req.PersonaKey, 64)
	req.InterviewerID = clampRunes(req.InterviewerID, 64)
}

func (s *Server) handleIVList(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	// v4.5 D3-1：三投影服务端过滤（?history_id= / ?direction_id=——04 §6.1）
	// r69：?history=1 返回 abandoned/expired 历史；默认只返回「可继续 asking + 已报告 reported」。
	history := r.URL.Query().Get("history") == "1" || r.URL.Query().Get("history") == "true"
	v, err := s.IV.ListWithHistory(acc.ID, r.URL.Query().Get("history_id"), r.URL.Query().Get("direction_id"), history)
	if err != nil {
		writeIVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"sessions": v})
}

// handleIVHeartbeat POST /api/interview/sessions/{sid}/heartbeat（r69 沉默超时兜底）。
func (s *Server) handleIVHeartbeat(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.IV.Heartbeat(acc.ID, r.PathValue("sid"))
	if err != nil {
		writeIVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleIVGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.IV.Get(acc.ID, r.PathValue("sid"))
	if err != nil {
		writeIVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleIVAnswer(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Text     string `json:"text"`
		AudioB64 string `json:"audio_b64"` // 云轨：服务端 ASR（answer_track=server 时云端转写权威）
		Mime     string `json:"mime"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	// v3.9.5 入参防滥用：作答文本截断（音频走 asr 网关自有上限）；mime/字段兑底
	ic := s.inputClamp()
	req.Text = clampRunes(req.Text, ic.answer)
	req.Mime = clampRunes(req.Mime, 64)
	var audio []byte
	if req.AudioB64 != "" {
		b, derr := base64.StdEncoding.DecodeString(req.AudioB64)
		if derr != nil {
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "audio_b64 解码失败")
			return
		}
		audio = b
	}
	v, err := s.IV.AnswerWithAudio(acc.ID, r.PathValue("sid"), req.Text, audio, orDefaultMime(req.Mime))
	if err != nil {
		writeIVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

// handleIVAnswerAudio v3.9：multipart 音频作答（App 云轨上传 WAV/MP4 文件，免 base64 膨胀）。
// 字段：audio（文件，必填 server 轨）+ text（端侧转写文本，云端转写失败时的兜底）。
func (s *Server) handleIVAnswerAudio(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if err := r.ParseMultipartForm(32 << 20); err != nil { // 与 bodyLimitFor 音频档对齐（5 分钟 16k mono WAV ≈ 9.6MB）
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "multipart 表单不合法: "+err.Error())
		return
	}
	text := r.FormValue("text")
	// v3.9.5：端侧兑底文本同样截断（云轨转写为权威，不受此限）
	text = clampRunes(text, s.inputClamp().answer)
	var audio []byte
	var mime string
	if f, hdr, ferr := r.FormFile("audio"); ferr == nil {
		b, rerr := io.ReadAll(f)
		_ = f.Close()
		if rerr != nil {
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "音频读取失败")
			return
		}
		audio, mime = b, hdr.Header.Get("Content-Type")
	}
	v, err := s.IV.AnswerWithAudio(acc.ID, r.PathValue("sid"), text, audio, orDefaultMime(mime))
	if err != nil {
		writeIVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func orDefaultMime(m string) string {
	if m == "" {
		return "audio/wav"
	}
	return m
}

func (s *Server) handleIVFinish(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	// r26：名额在 Create「开始即扣」；Finish 只做报告/状态收束（Finish 内部已调 FinishSessionV50），
	// 此处不再重复调用扣减路径——同一场不重复扣、中途放弃不退。
	// r84：客户端可传 completed / idle_timeout / silent_end / server_error。
	reason := "completed"
	var req struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil {
		if derr := json.NewDecoder(r.Body).Decode(&req); derr != nil && derr != io.EOF {
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
			return
		}
	}
	switch req.Reason {
	case "completed", "idle_timeout", "silent_end", "server_error":
		reason = req.Reason
	}
	v, err := s.IV.FinishWithReason(acc.ID, r.PathValue("sid"), reason)
	if err != nil {
		writeIVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, s.projectReport(v, r.PathValue("sid"), acc.ID))
}

func (s *Server) handleIVReport(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.IV.ReportView(acc.ID, r.PathValue("sid"), s.tier(acc.ID))
	if err != nil {
		writeIVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, s.projectReport(v, r.PathValue("sid"), acc.ID))
}

// handleIVVoid 未完成场次作废（r69：state='abandoned' + ended_reason='abandoned'，归历史列表）
func (s *Server) handleIVVoid(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if err := s.IV.Void(acc.ID, r.PathValue("sid")); err != nil {
		writeIVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"voided": true})
}

// projectReport 报告投影（r89：报告绑定场次——能面就能看报告）。
// 报告只发给本账号自己的场次（handler 已按 account 过滤），因此一律全量解锁：
// 免费档不再需要邀请码/首次免费快面门；sku/权益检查保留给未来跨账号场景。
func (s *Server) projectReport(rep map[string]any, sid, accountID string) map[string]any {
	entitled := true
	reason := "session_owner"
	if entitled {
		rep["tier"] = "pro"
		rep["report_unlocked"] = true
		rep["unlock_reason"] = reason
		return rep
	}
	free := s.Cfg.Server().Interview.ReportFreeFields
	out := map[string]any{
		"rubric":                rep["rubric"],
		"pressure_index":        rep["pressure_index"],
		"scene":                 rep["scene"],
		"persona":               rep["persona"],
		"mode":                  rep["mode"],
		"generated_at":          rep["generated_at"],
		"tier":                  "free",
		"report_unlocked":       false,
		"unlock_reason":         "free_projection",
		"seat":                  rep["seat"],
		"seat_name":             rep["seat_name"],
		"main_interviewer":      rep["main_interviewer"],
		"review_asset_id":       rep["review_asset_id"],
		"review_findings_count": rep["review_findings_count"],
		"ended_reason":          rep["ended_reason"],
		"warnings":              rep["warnings"],
	}
	for _, f := range free {
		if v, ok := rep[f]; ok {
			out[f] = v
		}
	}
	if dimsAny, ok := rep["dimensions"].([]any); ok {
		light := make([]map[string]any, 0, len(dimsAny))
		for _, dAny := range dimsAny {
			if d, ok := dAny.(map[string]any); ok {
				light = append(light, map[string]any{"dim": d["dim"], "name": d["name"], "level": d["level"]})
			}
		}
		out["dimensions_light"] = light
	}
	if answersAny, ok := rep["answers"].([]any); ok {
		out["answers_count"] = len(answersAny)
	}
	out["upgrade_note"] = "高级版解锁：8 维证据明细、逐题点评、建议卡、参考答案骨架、覆盖度地图"
	return out
}

// handleIVAudio TTS 三件套：{key}.wav / {key}.wav.vis / {key}.wav.tl
func (s *Server) handleIVAudio(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	// 键 = 32 位 hex 缓存键 + 三选一后缀；其余一律拒绝（路径穿越防护）
	var base string
	switch {
	case strings.HasSuffix(key, ".wav.tl"):
		base = strings.TrimSuffix(key, ".wav.tl")
	case strings.HasSuffix(key, ".wav.vis"):
		base = strings.TrimSuffix(key, ".wav.vis")
	case strings.HasSuffix(key, ".wav"):
		base = strings.TrimSuffix(key, ".wav")
	default:
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "非法音频键")
		return
	}
	if len(base) != 32 || strings.ContainsAny(base, "/\\.") {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "非法音频键")
		return
	}
	wav, vis, tl := s.IV.TTSPaths(base)
	path, ctype := wav, "audio/wav"
	if strings.HasSuffix(key, ".vis") {
		path, ctype = vis, "application/json; charset=utf-8"
	} else if strings.HasSuffix(key, ".tl") {
		path, ctype = tl, "application/json; charset=utf-8"
	}
	b, err := os.ReadFile(path)
	if err != nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "音频不存在或已过期")
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(b)
}

// handleInterviewReportV50 GET /api/interview/report/{id}（P50-16：逐题回顾/总评/诊断/导出标记）
func (s *Server) handleInterviewReportV50(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.IV.InterviewReportV50(acc.ID, r.PathValue("id"))
	if err != nil {
		if code, msg, ok := interview.AsErr(err); ok {
			writeDomainErr(w, code, msg)
			return
		}
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了")
		return
	}
	// v9.15.2：面试完成事件（报告首读成功 = 本场完成；事实表用，失败不阻塞）。
	s.track(acc.ID, "", "interview_completed", map[string]any{"session_id": r.PathValue("id")})
	WriteJSON(w, http.StatusOK, out)
}

// handleInterviewQuota GET /api/interview/quota（P50-13 ⑤ 名额横幅：快面/完整面试余量态 + paid）
func (s *Server) handleInterviewQuota(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.IV.QuotaV50(acc.ID)
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "名额读取失败")
		return
	}
	WriteJSON(w, http.StatusOK, out)
}
