package reviewasset

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

const sampleP1 = `{
  "panel": [
    {"expert_id":"AI_SCREENING_EXPERT","simulated_professional_title":"ATS 解析师","expertise":"关键词与结构","selection_rationale":"先过机器筛"},
    {"expert_id":"HR_EXPERT","simulated_professional_title":"HR 初筛","expertise":"匹配度与动机","selection_rationale":"六秒判断过不过"},
    {"expert_id":"INITIAL_INTERVIEWER","simulated_professional_title":"一面技术考官","expertise":"技术真实度","selection_rationale":"核对指标"},
    {"expert_id":"HIRING_MANAGER","simulated_professional_title":"用人经理","expertise":"落地与 ownership","selection_rationale":"90 天接不接得住"},
    {"expert_id":"COMPANY_EXECUTIVE","simulated_professional_title":"高管","expertise":"格局与判断","selection_rationale":"长期成色"}
  ],
  "expert_assessments": [
    {"expert_id":"HR_EXPERT","observations":["R001 匹配岗位方向但缺少团队规模","R002 年限符合"],"score_basis":"R001 是关键弱项；R002 支撑匹配。","criterion_scores":[3,4,3,4,3],"confidence":"high","decision":"advance_with_reservations","decision_rationale":"方向匹配，需确认团队规模"},
    {"expert_id":"INITIAL_INTERVIEWER","observations":["R003 营收翻倍但利润增长 10 倍，指标自相矛盾","R004 缺少计算口径"],"score_basis":"R003 是硬矛盾；R004 需追问口径。","criterion_scores":[2,2,1,3,2],"confidence":"medium","decision":"request_clarification","decision_rationale":"指标口径必须先说清"},
    {"expert_id":"HIRING_MANAGER","observations":["R005 没有 90 天计划","R006 承重墙经历不足"],"score_basis":"R005/R006 影响落地判断。","criterion_scores":[3,2,2,2,3],"confidence":"medium","decision":"advance_with_reservations","decision_rationale":"需要补 90 天落地思路"},
    {"expert_id":"COMPANY_EXECUTIVE","observations":["R007 缺少行业判断"],"score_basis":"R007 是高管面主要缺口。","criterion_scores":[3,3,3,2,3],"confidence":"low","decision":"request_clarification","decision_rationale":"需要看长期判断"}
  ],
  "consolidated_findings": [
    {"finding_id":"F001","type":"inconsistency","title":"指标自相矛盾：营收翻倍但利润增长 10 倍","expert_ids":["INITIAL_INTERVIEWER"],"dimensions":["EVIDENCE_AND_CREDIBILITY"],"resume_source_ids":["R003"],"jd_requirement_ids":["J001"],"missing_evidence_ids":[],"evidence_status":"partially_demonstrated","explanation":"同一段经历的两个指标方向相反，需要候选人给计算口径。","practical_impact":"面试官会直接质疑真实性","recommendation":"补充口径并给出反例","action_category":"candidate_confirmation","priority":"P0","confidence":"high"},
    {"finding_id":"F002","type":"evidence_gap","title":"没有 90 天落地计划","expert_ids":["HIRING_MANAGER"],"dimensions":["JOB_ALIGNMENT"],"resume_source_ids":["R005"],"jd_requirement_ids":["J002"],"missing_evidence_ids":["M001"],"evidence_status":"not_evidenced","explanation":"简历没有体现入职后的优先级与承重墙判断。","practical_impact":"用人经理无法判断落地速度","recommendation":"补一段 90 天计划","action_category":"interview_preparation","priority":"P1","confidence":"medium"},
    {"finding_id":"F003","type":"strength","title":"有跨部门推动经验","expert_ids":["HR_EXPERT"],"dimensions":["COLLABORATION"],"resume_source_ids":["R002"],"jd_requirement_ids":["J003"],"missing_evidence_ids":[],"evidence_status":"demonstrated","explanation":"有明确协作结果。","practical_impact":"正向","recommendation":"保留","action_category":"resume_edit","priority":"P3","confidence":"high"}
  ],
  "missing_evidence_items": [
    {"missing_evidence_id":"M001","description":"缺少 90 天落地计划","resume_source_ids":["R005"],"jd_requirement_ids":["J002"],"needed_to_resolve":"候选人补充优先级与承重墙判断"}
  ],
  "keyword_plan": {
    "terms_to_add_or_strengthen": [{"term":"SQL 优化","requirement_id":"J001","target_source_id":"R003","requires_candidate_confirmation":true}],
    "terms_not_to_claim_without_evidence": ["团队规模 20 人"]
  },
  "scorecard": {"dimensions":[{"dimension_id":"JOB_ALIGNMENT","original_score":62,"projected_score":74}],"primary_projection_revision_ids":[]},
  "synthesis": {"overall_recommendation":"advance_with_reservations","recommendation_rationale":"方向匹配但真实度需核","agreement_summary":"真实度是主要分歧"}
}`

func sampleAsset(t *testing.T) *Asset {
	t.Helper()
	raw, err := ParseJSON(sampleP1)
	if err != nil {
		t.Fatalf("ParseJSON: %v", err)
	}
	return Build(BuildInput{
		AccountID: "acc_a", ReviewID: "rv_a", HistoryID: "ver_a", SnapshotID: "snap_a",
		TargetRole: "Backend Engineer", CompanyName: "Acme", JDHash: "jd_a",
		Seat: DefaultSeat, Source: SourceReview, Raw: raw, ScoreJSON: `{"original_overall":62,"projected_overall":74}`,
	})
}

// TestBuildAndDigestPerSeat：五席描述/关注点/问题/证据归一，且摘要按所选主面试官区分。
func TestBuildAndDigestPerSeat(t *testing.T) {
	a := sampleAsset(t)
	if a.ID == "" || !strings.HasPrefix(a.ID, "ra_") {
		t.Fatalf("资产 id 未生成：%q", a.ID)
	}
	if len(a.Findings()) != 3 {
		t.Fatalf("findings = %d，期望 3", len(a.Findings()))
	}
	panel := a.Panel()
	if panel == nil || len(panel.Seats) != 4 {
		t.Fatalf("panel seats = %+v，期望 4 席", panel)
	}
	if strings.TrimSpace(a.SeatDescription) == "" || strings.TrimSpace(a.SeatFocus) == "" {
		t.Fatalf("主席描述/关注点为空：%q / %q", a.SeatDescription, a.SeatFocus)
	}
	if !strings.Contains(a.SeatFocus, "团队规模") {
		t.Fatalf("Ruth 关注点未取到 HR 评审：%q", a.SeatFocus)
	}

	// Vera：只能围绕指标矛盾；不能出现 Dean 的 90 天问题。
	veraText, vera := DigestText(a, "vera")
	for _, want := range []string{"Vera · 测谎仪", "指标自相矛盾", "技术真实度", "证据"} {
		if !strings.Contains(veraText, want) {
			t.Errorf("Vera 摘要缺 %q：%s", want, veraText)
		}
	}
	if strings.Contains(veraText, "90 天落地计划") {
		t.Errorf("Vera 摘要泄漏了 Dean 的问题：%s", veraText)
	}
	if vera.FindingsCount != 3 || len(vera.Findings) == 0 {
		t.Fatalf("Vera 摘要计数/问题 = %d/%d", vera.FindingsCount, len(vera.Findings))
	}

	// Dean：90 天问题；不能出现 Vera 的指标矛盾（按席过滤）。
	deanText, _ := DigestText(a, "dean")
	if !strings.Contains(deanText, "90 天落地计划") || !strings.Contains(deanText, "Dean · Bar Raiser") {
		t.Errorf("Dean 摘要缺 90 天问题：%s", deanText)
	}
	if strings.Contains(deanText, "指标自相矛盾") {
		t.Errorf("Dean 摘要泄漏了 Vera 的问题：%s", deanText)
	}

	// Ruth：HR 观察 + ATS/HR 发现（AI 初筛归 Ruth）。
	ruthText, _ := DigestText(a, "ruth")
	if !strings.Contains(ruthText, "团队规模") {
		t.Errorf("Ruth 摘要缺 HR 关注点：%s", ruthText)
	}

	for _, seat := range []string{"ruth", "vera", "dean", "sterling"} {
		text, d := DigestText(a, seat)
		if EstimateTokens(text) > MaxDigestTokens {
			t.Errorf("%s 摘要 %d tokens > %d", seat, EstimateTokens(text), MaxDigestTokens)
		}
		if d.Seat != seat || d.SeatName != SeatName(seat) {
			t.Errorf("%s 摘要席位 = %s/%s", seat, d.Seat, d.SeatName)
		}
		if strings.Contains(text, "CANDIDATE_RESUME_UNITS") || strings.Contains(text, "P1_REVIEW") {
			t.Errorf("%s 摘要把 P1 原文/提示词带进来了", seat)
		}
	}
}

// TestDigestTokenCap：超长资产必须压到 ≤1500 tokens，且保留问题/风险/证据结构。
func TestDigestTokenCap(t *testing.T) {
	long := strings.Repeat("这是一条很长的评审问题描述，用来触发摘要压缩。", 400)
	raw := map[string]any{
		"panel": []any{map[string]any{"expert_id": "INITIAL_INTERVIEWER", "simulated_professional_title": "一面", "expertise": long, "selection_rationale": long}},
		"expert_assessments": []any{map[string]any{
			"expert_id": "INITIAL_INTERVIEWER", "observations": []any{long, long, long},
			"score_basis": long, "decision": "request_clarification", "decision_rationale": long,
		}},
		"consolidated_findings": []any{
			map[string]any{"finding_id": "F001", "type": "inconsistency", "title": long, "expert_ids": []any{"INITIAL_INTERVIEWER"}, "priority": "P0", "explanation": long, "resume_source_ids": []any{"R001"}},
			map[string]any{"finding_id": "F002", "type": "evidence_gap", "title": long, "expert_ids": []any{"INITIAL_INTERVIEWER"}, "priority": "P1", "explanation": long, "resume_source_ids": []any{"R002"}},
		},
		"missing_evidence_items": []any{map[string]any{"description": long, "resume_source_ids": []any{"R003"}}},
	}
	a := Build(BuildInput{AccountID: "a", ReviewID: "r", HistoryID: "h", Seat: "vera", Source: SourceReview, Raw: raw})
	text, _ := DigestText(a, "vera")
	if EstimateTokens(text) > MaxDigestTokens {
		t.Fatalf("摘要 %d tokens > %d", EstimateTokens(text), MaxDigestTokens)
	}
	if len([]rune(text)) > MaxDigestTokens*4 {
		t.Fatalf("摘要字符 %d > %d", len([]rune(text)), MaxDigestTokens*4)
	}
}

// TestBackfillSafeAndIdempotent：旧 rewrite→review 安全回填；跳过无 history、不覆盖已有、variant 继承。
func TestBackfillSafeAndIdempotent(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "asset.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db := st.DB
	now := time.Now().UTC().Format(time.RFC3339)
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("exec: %v\n%s", err, q)
		}
	}
	mustExec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_a','a@t.local',?,?),('acc_b','b@t.local',?,?)`, now, now, now, now)
	hist := func(id, acc string) {
		mustExec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,created_at)
			VALUES(?,?,'','review_rewrite','',0,'正文',?,?)`, id, acc, "h_"+id, now)
	}
	hist("ver_a", "acc_a")
	hist("ver_b", "acc_a")
	hist("ver_c", "acc_a")
	hist("ver_x", "acc_a")
	hist("ver_y", "acc_a")
	if _, err := db.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,company_name,jd_hash,kind,units_json,p1_output,derived_json,score_json,status,prompt_version,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		"rv_a", "acc_a", "snap_a", "hash_a", "professional", "Backend Engineer", "Acme", "jd_a", "full", "[]", sampleP1, `{"findings":[]}`, `{"original_overall":62}`, "done", "4.3", now); err != nil {
		t.Fatal(err)
	}
	// 两条 rewrite：一条有 new_history_id，一条历史被删（找不到 → 跳过）。
	for _, row := range []struct{ id, hist string }{{"rw_a", "ver_a"}, {"rw_missing", "ver_gone"}} {
		mustExec(`INSERT INTO rewrite_runs(id,account_id,review_id,submission_id,template_id,status,new_history_id,created_at,completed_at)
			VALUES(?,?,?,?,?,'done',?,?,?)`, row.id, "acc_a", "rv_a", "sub_"+row.id, "t1", row.hist, now, now)
	}
	// 已有资产（source=review）不得被回填覆盖。
	mustExec(`INSERT INTO review_assets(id,account_id,review_id,history_id,seat,seat_description,seat_focus,findings_json,risks_json,evidence_json,panel_json,score_json,source,created_at)
		VALUES('ra_exist','acc_a','rv_a','ver_x','vera','已有','已有','[]','[]','[]','{}','{}','review',?)`, now)
	// variant：ver_y 由 ver_a 复制（父资产回填完成后才复制）。
	mustExec(`INSERT INTO variant_runs(id,account_id,mode,master_history_id,company_name,jd_hash,status,output_history_id,created_at,completed_at)
		VALUES('vr_a','acc_a','standard','ver_a','Acme Two','jd_two','done','ver_y',?,?)`, now, now)

	// 第一次回填：ver_a（rewrite）+ ver_y（variant）；ver_b/ver_c 没有 rewrite/variant 来源 → 不回填。
	n, err := Backfill(db, 100)
	if err != nil {
		t.Fatalf("Backfill: %v", err)
	}
	if n != 2 {
		t.Fatalf("backfill 写入 %d 条，期望 2（ver_a + variant ver_y）", n)
	}
	a, err := GetByHistory(db, "acc_a", "ver_a")
	if err != nil {
		t.Fatalf("ver_a 无资产：%v", err)
	}
	if a.Source != SourceBackfill || len(a.Findings()) != 3 {
		t.Fatalf("ver_a source/findings = %s/%d", a.Source, len(a.Findings()))
	}
	if a.Seat != DefaultSeat {
		t.Fatalf("ver_a seat = %s，期望默认 %s", a.Seat, DefaultSeat)
	}
	vy, err := GetByHistory(db, "acc_a", "ver_y")
	if err != nil {
		t.Fatalf("variant ver_y 无资产：%v", err)
	}
	if vy.Source != SourceBackfill || vy.ReviewID != "rv_a" || len(vy.Findings()) != 3 {
		t.Fatalf("variant 继承 = source %s review %s findings %d", vy.Source, vy.ReviewID, len(vy.Findings()))
	}
	if vy.TargetRole != "Backend Engineer" {
		t.Fatalf("variant 目标岗位 = %q", vy.TargetRole)
	}
	// 已有资产不被覆盖（seat 仍 vera，仍 ra_exist）。
	ex, err := GetByHistory(db, "acc_a", "ver_x")
	if err != nil || ex.ID != "ra_exist" || ex.Seat != "vera" {
		t.Fatalf("已有资产被覆盖：%+v err=%v", ex, err)
	}
	// 找不到 history 的 rewrite 被跳过。
	if _, err := GetByHistory(db, "acc_a", "ver_gone"); err != sql.ErrNoRows {
		t.Fatalf("找不到 history 的 rewrite 不应回填，err=%v", err)
	}
	// 幂等：第二次 0 条，行数不变。
	n2, err := Backfill(db, 100)
	if err != nil {
		t.Fatalf("Backfill 2: %v", err)
	}
	if n2 != 0 {
		t.Fatalf("第二次回填写入 %d 条，期望 0", n2)
	}
	var cnt int
	_ = db.QueryRow(`SELECT COUNT(1) FROM review_assets WHERE account_id='acc_a'`).Scan(&cnt)
	if cnt != 3 {
		t.Fatalf("资产行数 = %d，期望 3（ver_a + 既有 ver_x + variant ver_y）", cnt)
	}
	// 跨账号不可读。
	if _, err := GetByHistory(db, "acc_b", "ver_a"); err != sql.ErrNoRows {
		t.Fatalf("跨账号读取应 ErrNoRows，实际 %v", err)
	}
	// EnsureForHistory 对已有资产返回 false；对无来源版本返回 false；对不存在版本 ErrNoRows。
	if ok, err := EnsureForHistory(db, "acc_a", "ver_a"); err != nil || ok {
		t.Fatalf("EnsureForHistory 已有资产 = %v/%v", ok, err)
	}
	if ok, err := EnsureForHistory(db, "acc_a", "ver_b"); err != nil || ok {
		t.Fatalf("EnsureForHistory 无来源 = %v/%v", ok, err)
	}
	if _, err := EnsureForHistory(db, "acc_b", "ver_a"); err != sql.ErrNoRows {
		t.Fatalf("跨账号 EnsureForHistory 应 ErrNoRows，实际 %v", err)
	}
}

// TestPayloadDoesNotLeakPrompt：GET 回包给摘要/归一字段，但不含简历正文/P1 原文。
func TestPayloadDoesNotLeakPrompt(t *testing.T) {
	a := sampleAsset(t)
	out := Payload(a, "vera")
	if out["id"] != a.ID || out["findings_count"] != 3 {
		t.Fatalf("payload id/count = %v/%v", out["id"], out["findings_count"])
	}
	raw, _ := json.Marshal(out)
	for _, bad := range []string{"CANDIDATE_RESUME_UNITS", "full_text", "resume_text", "P1_REVIEW_EN"} {
		if strings.Contains(string(raw), bad) {
			t.Fatalf("payload 泄漏 %q", bad)
		}
	}
	if !strings.Contains(string(raw), "指标自相矛盾") {
		t.Fatalf("payload 未带该席问题")
	}
}
