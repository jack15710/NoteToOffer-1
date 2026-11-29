package student

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"pivotpath/server/internal/store"
)

func storeOf(svc *Service) *store.Store { return &store.Store{DB: svc.DB} }

func testDB(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "student.db"))
	if err != nil {
		t.Fatalf("store open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// newSvc 带可热更参数表的服务（模拟配置中心）。
func newSvc(t *testing.T, params map[string]any) (*Service, *store.Store) {
	t.Helper()
	st := testDB(t)
	svc := New(st.DB, nil, func(key string) (any, bool) {
		v, ok := params[key]
		return v, ok
	})
	return svc, st
}

func seedSchool(t *testing.T, st *store.Store) {
	t.Helper()
	_, err := st.DB.Exec(`INSERT INTO schools (id,name,domain,settings_json,created_at) VALUES('demo_school','Demo U','demo.edu','{"demo":true}','2026-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatalf("seed school: %v", err)
	}
}

func ensureAccount(t *testing.T, st *store.Store, id string) {
	t.Helper()
	_, err := st.DB.Exec(`INSERT OR IGNORE INTO accounts (id,email,pass_hash,display_name,created_at,updated_at)
		VALUES(?,?, '', 'Test', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, id, id+"@test.local")
	if err != nil {
		t.Fatalf("ensure account: %v", err)
	}
}

func onboard(t *testing.T, svc *Service, accountID string) *Profile {
	t.Helper()
	ensureAccount(t, storeOf(svc), accountID)
	p, err := svc.Onboard(accountID, OnboardingRequest{
		SchoolID: "demo_school", Major: "Information Systems", Degree: "BS", GradTerm: "Spring", GradYear: 2027,
	})
	if err != nil {
		t.Fatalf("onboard: %v", err)
	}
	return p
}

func TestOnboardingValidationAndSchoolOptional(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)

	if _, err := svc.Onboard("acc1", OnboardingRequest{GradYear: 2027}); err == nil {
		t.Fatal("缺少 major 应报错")
	}
	if _, err := svc.Onboard("acc1", OnboardingRequest{Major: "Information Systems"}); err == nil {
		t.Fatal("缺少 grad_year 应报错")
	}
	if _, err := svc.Onboard("acc1", OnboardingRequest{SchoolID: "nope", Major: "Information Systems", GradYear: 2027}); err == nil {
		t.Fatal("不存在的学校应报错")
	}
	// 无学校也合法（W1-02 验收）
	p, err := svc.Onboard("acc1", OnboardingRequest{Major: "Information Systems", GradYear: 2027, GradTerm: "Spring"})
	if err != nil {
		t.Fatalf("无学校 onboarding 应合法: %v", err)
	}
	if p.SchoolID != "" || p.AccountMode != "student" {
		t.Fatalf("profile 异常: %+v", p)
	}
	// 幂等重复提交
	p2, err := svc.Onboard("acc1", OnboardingRequest{Major: "Data Science", GradYear: 2028})
	if err != nil || p2.Major != "Data Science" {
		t.Fatalf("重复 onboarding 应更新: %v %+v", err, p2)
	}
	var consent int
	if err := st.DB.QueryRow(`SELECT COUNT(1) FROM consent_records WHERE account_id='acc1'`).Scan(&consent); err != nil {
		t.Fatal(err)
	}
	if consent < 2 {
		t.Fatalf("consent 记录太少: %d", consent)
	}
}

func TestHomeNextActionPriority(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	p := onboard(t, svc, "acc1")

	home, err := svc.Home("acc1")
	if err != nil {
		t.Fatalf("home: %v", err)
	}
	if home.NextAction.Kind != "find_direction" {
		t.Fatalf("无方向应 find_direction，得到 %s", home.NextAction.Kind)
	}
	if _, err := svc.Resolve("acc1", "Data Analytics"); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	home, _ = svc.Home("acc1")
	if home.NextAction.Kind != "record_brag" {
		t.Fatalf("有方向无 brag 应 record_brag，得到 %s", home.NextAction.Kind)
	}
	if _, err := svc.CreateBrag("acc1", BragRequest{Text: "48h 数据分析比赛，3 人队，我负责 SQL，前 10"}); err != nil {
		t.Fatalf("brag: %v", err)
	}
	home, _ = svc.Home("acc1")
	if home.NextAction.Kind != "build_resume" {
		t.Fatalf("有 brag 无简历应 build_resume，得到 %s", home.NextAction.Kind)
	}
	if _, err := svc.SaveEducation("acc1", EducationDetails{GPA: "3.4", RelevantCoursework: []string{"Database Management"}}); err != nil {
		t.Fatalf("education: %v", err)
	}
	home, _ = svc.Home("acc1")
	if home.NextAction.Kind != "practice_interview" {
		t.Fatalf("有简历未面试应 practice_interview，得到 %s", home.NextAction.Kind)
	}
	if _, err := st.DB.Exec(`INSERT INTO interview_sessions (id,account_id,mode,type,state,q_total,q_index,created_at,updated_at)
		VALUES('iv1','acc1','drill','mini','reported',6,6,'2026-11-01T00:00:00Z','2026-11-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	home, _ = svc.Home("acc1")
	if home.NextAction.Kind != "apply_checklist" {
		t.Fatalf("全部就绪应 apply_checklist，得到 %s", home.NextAction.Kind)
	}
	if p != nil && home.Readiness.DirectionSelected != true {
		t.Fatal("readiness 方向状态错误")
	}
}

func insertPath(t *testing.T, st *store.Store, id, major, dir string, sample int, src string) {
	t.Helper()
	ms, _ := json.Marshal([]Milestone{{Year: 2, Semester: "2025 秋", Action: "参加比赛", Evidence: "排名/角色", Kind: "core"}})
	_, err := st.DB.Exec(`INSERT INTO alumni_paths (id,school_id,major,direction,title,sample_size,year_from,year_to,
		source,confidence,milestones_json,courses_json,activities_json,employers_json,updated_at)
		VALUES(?,?,?,?,?,?,2023,2026,?,?,?,'[]','[]','[]','2026-01-01T00:00:00Z')`,
		id, "demo_school", major, dir, dir+" path", sample, src, "high", string(ms))
	if err != nil {
		t.Fatalf("insert path: %v", err)
	}
}

func TestCohortBaselineSampleGate(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	onboard(t, svc, "acc1")
	insertPath(t, st, "p1", "Information Systems", "Data Analytics", 20, "school_survey")
	insertPath(t, st, "p2", "Information Systems", "IT Consulting", 17, "school_survey")

	ds, err := svc.Directions("acc1")
	if err != nil {
		t.Fatalf("directions: %v", err)
	}
	if !ds.CohortBaseline.Available || ds.CohortBaseline.SampleSize != 37 {
		t.Fatalf("样本 37 应可用: %+v", ds.CohortBaseline)
	}
	if ds.CohortBaseline.Demo != true {
		t.Fatal("demo 学校应标 demo=true")
	}
	for _, c := range ds.Cards {
		if c.CohortNote == "" {
			t.Fatalf("有 cohort 时卡片应有 cohort_note: %s", c.Title)
		}
		if len(c.Reasons) == 0 {
			t.Fatalf("卡片必须有理由（引用学生输入）: %s", c.Title)
		}
	}
	// 低样本专业：3 人 → available=false 且不得出现「本校 X%」
	insertPath(t, st, "p3", "Biology", "Research / Lab", 3, "alumni_opt_in")
	ensureAccount(t, st, "bio1")
	if _, err := svc.Onboard("bio1", OnboardingRequest{SchoolID: "demo_school", Major: "Biology", GradYear: 2027}); err != nil {
		t.Fatal(err)
	}
	bds, err := svc.Directions("bio1")
	if err != nil {
		t.Fatal(err)
	}
	if bds.CohortBaseline.Available {
		t.Fatal("样本 <10 不应 available")
	}
	if strings.Contains(bds.CohortBaseline.Note, "%") {
		t.Fatalf("样本不足时不得出现百分比: %q", bds.CohortBaseline.Note)
	}
	for _, c := range bds.Cards {
		if c.CohortNote != "" {
			t.Fatalf("样本不足时 cohort_note 必须为空: %+v", c)
		}
		if strings.Contains(c.MajorNote, "本校") && !strings.Contains(c.MajorNote, "非本校") {
			t.Fatalf("major_note 不得暗示本校数据: %q", c.MajorNote)
		}
	}
}

func TestBragReasonsQuoteStudentInput(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	onboard(t, svc, "acc1")
	if _, err := svc.CreateBrag("acc1", BragRequest{Text: "用 SQL 做了校园出勤看板，12 万行数据"}); err != nil {
		t.Fatal(err)
	}
	ds, err := svc.Directions("acc1")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range ds.Cards {
		for _, r := range c.Reasons {
			if r.Source == "brag" && strings.Contains(r.Quote, "SQL") {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("有 brag 时理由必须引用学生原文（source=brag）")
	}
}

func TestPathSemesterCapAndNoInventedDates(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	onboard(t, svc, "acc1")
	if _, err := st.DB.Exec(`INSERT INTO activity_opportunities
		(id,school_id,title,type,deadline,tags_json,evidence_template_json,source,status,created_at)
		VALUES('ao1','demo_school','Career Fair','career_fair','2026-12-01','[]','["投了几家"]','seed','published','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	p, err := svc.Path("acc1", "Data Analytics")
	if err != nil {
		t.Fatal(err)
	}
	perSem := map[string]int{}
	for _, m := range p.Milestones {
		perSem[m.Semester]++
		if m.DeadlineKind == "" {
			t.Fatalf("节点必须有 deadline_kind: %+v", m)
		}
		if m.DeadlineKind == "date" {
			t.Fatalf("不得编造具体日期 deadline: %+v", m)
		}
	}
	for sem, n := range perSem {
		if n > 3 {
			t.Fatalf("学期 %s 超过 3 个 action: %d", sem, n)
		}
	}
	schoolFound := false
	for _, m := range p.Milestones {
		if m.Source == "school_activity" {
			schoolFound = true
		}
	}
	if !schoolFound {
		t.Fatal("学校活动应合并为 school_activity 节点")
	}
}

func TestActivityAdviceQuotaAndDiscipline(t *testing.T) {
	svc, st := newSvc(t, map[string]any{"free.ai_actions_per_month": 2})
	seedSchool(t, st)
	onboard(t, svc, "acc1")
	adv, err := svc.ActivityAdvice(context.Background(), "acc1", AdviceRequest{
		Activity: "校内 48h 数据分析比赛", Type: "competition", Hours: 24, Direction: "Data Analytics",
	})
	if err != nil {
		t.Fatalf("advice: %v", err)
	}
	if adv.Verdict != "worth_it" && adv.Verdict != "maybe" && adv.Verdict != "skip" {
		t.Fatalf("verdict 非法: %s", adv.Verdict)
	}
	if !strings.Contains(adv.BulletDraft, "待核实") {
		t.Fatalf("bullet 必须标待核实: %q", adv.BulletDraft)
	}
	for _, bad := range []string{"保证", "包就业", "一定能拿"} {
		if strings.Contains(adv.Reason+adv.BulletDraft, bad) {
			t.Fatalf("出现承诺式文案: %s", bad)
		}
	}
	if len(adv.EvidenceToCapture) < 3 {
		t.Fatal("必须给 3 条以上 evidence 捕获项")
	}
	// 第二次用完额度，第三次 429
	if _, err := svc.ActivityAdvice(context.Background(), "acc1", AdviceRequest{Activity: "社团招新"}); err != nil {
		t.Fatalf("第二次应可用: %v", err)
	}
	_, err = svc.ActivityAdvice(context.Background(), "acc1", AdviceRequest{Activity: "又一个活动"})
	if code, _, ok := AsErr(err); !ok || code != CodeQuotaExceeded {
		t.Fatalf("第三次应 QUOTA_EXCEEDED，得到 %v", err)
	}
}

func TestCourseSuggestionNoSilentOverwrite(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	onboard(t, svc, "acc1")
	own := []string{"My Own Course 1", "My Own Course 2", "My Own Course 3", "My Own Course 4"}
	if _, err := svc.SaveEducation("acc1", EducationDetails{RelevantCoursework: own}); err != nil {
		t.Fatal(err)
	}
	sug, err := svc.SuggestCourses("acc1")
	if err != nil {
		t.Fatal(err)
	}
	if sug.DefaultCount != 6 || sug.Range != "4-8" || !sug.RequiresConfirmation {
		t.Fatalf("课程建议口径错误: %+v", sug)
	}
	if len(sug.Keep) < 4 || len(sug.Keep) > 8 {
		t.Fatalf("keep 必须 4–8: %d", len(sug.Keep))
	}
	// 建议不得覆盖用户已填课程
	ed, _ := svc.EducationDetails("acc1")
	if len(ed.RelevantCoursework) != 4 || ed.RelevantCoursework[0] != "My Own Course 1" {
		t.Fatalf("课程被静默覆盖: %v", ed.RelevantCoursework)
	}
	// 超过 8 门拒绝
	if _, err := svc.SaveEducation("acc1", EducationDetails{RelevantCoursework: make([]string, 9)}); err == nil {
		t.Fatal(">8 门应拒绝")
	}
}

func TestRecordExportWithoutExperience(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	onboard(t, svc, "acc1")
	rec, err := svc.Record("acc1")
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if rec.Profile == nil || rec.Profile.Major != "Information Systems" {
		t.Fatalf("record 缺 profile: %+v", rec.Profile)
	}
	md := rec.Markdown()
	for _, want := range []string{"Career Record", "教育", "Activities & Leadership", "证据（brag）"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown 缺 %q", want)
		}
	}
}

func TestShareCardNoPrivateText(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	onboard(t, svc, "acc1")
	if _, err := svc.CreateBrag("acc1", BragRequest{Text: "绝密：我在某公司实习的内部数据 12345"}); err != nil {
		t.Fatal(err)
	}
	card, err := svc.CreateShareCard("acc1", "direction")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(card)
	if strings.Contains(string(b), "绝密") {
		t.Fatal("分享卡泄漏 brag 原文")
	}
	pub, err := svc.PublicShareCard(card.Slug)
	if err != nil {
		t.Fatal(err)
	}
	pb, _ := json.Marshal(pub)
	if strings.Contains(string(pb), "绝密") {
		t.Fatal("公开分享卡泄漏 brag 原文")
	}
}

func TestDeleteDataAnonymizes(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	onboard(t, svc, "acc1")
	if _, err := svc.CreateBrag("acc1", BragRequest{Text: "要删除的记录"}); err != nil {
		t.Fatal(err)
	}
	out, err := svc.DeleteData("acc1")
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if out["brags"] != 1 {
		t.Fatalf("应删除 1 条 brag，得到 %v", out)
	}
	var text, status string
	_ = st.DB.QueryRow(`SELECT transcript_text,status FROM work_events WHERE account_id='acc1'`).Scan(&text, &status)
	if text != "" || status != "deleted" {
		t.Fatalf("明细未清空: %q %q", text, status)
	}
	if p, _ := svc.GetProfile("acc1"); p != nil {
		t.Fatal("profile 应删除")
	}
	var anon int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM student_events WHERE account_id='anon'`).Scan(&anon)
	if anon == 0 {
		t.Fatal("事件应匿名化保留计数")
	}
}

func TestReferralRedeemOnce(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	onboard(t, svc, "inviter")
	onboard(t, svc, "invitee")
	ref, err := svc.MyReferral("inviter")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ref.Code, "PP-") {
		t.Fatalf("邀请码格式错误: %s", ref.Code)
	}
	if _, err := svc.RedeemReferral("invitee", ref.Code); err != nil {
		t.Fatalf("兑换失败: %v", err)
	}
	if _, err := svc.RedeemReferral("invitee2", ref.Code); err == nil {
		t.Fatal("同一码不能重复兑换")
	}
}

func TestQuotaDefaultsWhenConfigMissing(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	onboard(t, svc, "acc1")
	st1 := svc.QuotaStateOf("acc1", FeatureAIActions)
	// r91：测试期默认权益统一放大到 50（ParamDefaults 同步），此处断言默认兜底值。
	if st1.Limit != 50 {
		t.Fatalf("缺配置时应用默认 50，得到 %d", st1.Limit)
	}
}

func TestOrgCodeGrantsProAndStudentMode(t *testing.T) {
	svc, st := newSvc(t, map[string]any{"org_code.pro_days": 30})
	seedSchool(t, st)
	ensureAccount(t, st, "acc_org")
	if _, err := st.DB.Exec(`INSERT INTO campus_programs (id,kind,name,code,school_id,pro_days,seats,status,created_at)
		VALUES('cp1','org_code','Data Club','DATACLUB30','demo_school',30,100,'active','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	out, err := svc.RedeemOrgCode("acc_org", "dataclub30")
	if err != nil {
		t.Fatalf("redeem org code: %v", err)
	}
	if out["plan"] != "season" {
		t.Fatalf("兑换后应为 season，得到 %v", out["plan"])
	}
	if svc.Mode("acc_org") != "student" {
		t.Fatal("兑换后应切到学生模式")
	}
	var n int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM school_memberships WHERE account_id='acc_org' AND school_id='demo_school'`).Scan(&n)
	if n != 1 {
		t.Fatalf("应建立 school membership: %d", n)
	}
	if _, err := svc.RedeemOrgCode("acc_org", "nope"); err == nil {
		t.Fatal("无效 code 必须报错")
	}
}

func TestReferralBonusCountedInQuota(t *testing.T) {
	svc, st := newSvc(t, map[string]any{"referral.reward_ai_actions": 3, "free.ai_actions_per_month": 1})
	seedSchool(t, st)
	onboard(t, svc, "inviter")
	onboard(t, svc, "invitee")
	ref, _ := svc.MyReferral("inviter")
	if _, err := svc.RedeemReferral("invitee", ref.Code); err != nil {
		t.Fatal(err)
	}
	st1 := svc.QuotaStateOf("invitee", FeatureAIActions)
	if st1.Remaining != 1+3 {
		t.Fatalf("奖励后剩余应为 4（1 额度 + 3 奖励），得到 %d", st1.Remaining)
	}
	// 用掉 4 次后拒绝
	for i := 0; i < 4; i++ {
		if _, err := svc.Consume("invitee", FeatureAIActions); err != nil {
			t.Fatalf("第 %d 次应可用: %v", i+1, err)
		}
	}
	if _, err := svc.Consume("invitee", FeatureAIActions); err == nil {
		t.Fatal("额度+奖励用尽后应拒绝")
	}
}

func TestStreakCountsRecordsNotDays(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	onboard(t, svc, "acc_streak")
	// 同一天两条：ThisWeek 必须算 2 条（历史 bug：按天去重后只算 1）
	for i := 0; i < 2; i++ {
		if _, err := svc.CreateBrag("acc_streak", BragRequest{Text: "同一天的第 " + itoaT(i) + " 条记录"}); err != nil {
			t.Fatal(err)
		}
	}
	stk := svc.streak("acc_streak")
	if stk.ThisWeek != 2 {
		t.Fatalf("本周条数应为 2，得到 %d", stk.ThisWeek)
	}
	if stk.Days < 1 {
		t.Fatal("连续天数应 >=1")
	}
}

func itoaT(i int) string { return string(rune('0' + i)) }

func TestApplicationCRUDAndTenantScope(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	onboard(t, svc, "acc_app")
	onboard(t, svc, "acc_other")

	if _, err := svc.CreateApplication("acc_app", ApplicationInput{Role: "Data Analyst"}); err == nil {
		t.Fatal("缺 company 必须报错")
	}
	if _, err := svc.CreateApplication("acc_app", ApplicationInput{Company: "Acme", Status: "hired"}); err == nil {
		t.Fatal("非法 status 必须报错")
	}
	a, err := svc.CreateApplication("acc_app", ApplicationInput{Company: "Acme", Role: "Data Analyst", Source: "job_board"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if a.Status != "saved" || a.AppliedAt != "" {
		t.Fatalf("默认应为 saved 且无 applied_at: %+v", a)
	}
	applied := "applied"
	upd, err := svc.UpdateApplication("acc_app", a.ID, ApplicationPatch{Status: &applied})
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if upd.Status != "applied" || upd.AppliedAt == "" {
		t.Fatalf("改 applied 应自动补 applied_at: %+v", upd)
	}
	// 跨账户不可见/不可改
	if _, err := svc.GetApplication("acc_other", a.ID); err == nil {
		t.Fatal("跨账户读取必须失败")
	}
	if _, err := svc.UpdateApplication("acc_other", a.ID, ApplicationPatch{Notes: strPtr("x")}); err == nil {
		t.Fatal("跨账户更新必须失败")
	}
	if err := svc.DeleteApplication("acc_other", a.ID); err == nil {
		t.Fatal("跨账户删除必须失败")
	}
	if err := svc.DeleteApplication("acc_app", a.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if n := len(mustApps(t, svc, "acc_app")); n != 0 {
		t.Fatalf("删除后应为空: %d", n)
	}
}

func TestApplyChecklistProgress(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	onboard(t, svc, "acc_cl")
	cl, err := svc.Checklist("acc_cl")
	if err != nil {
		t.Fatal(err)
	}
	if cl.Total != 0 || cl.Items[0].Done {
		t.Fatalf("空投递板状态错误: %+v", cl)
	}
	for i := 0; i < 3; i++ {
		if _, err := svc.CreateApplication("acc_cl", ApplicationInput{
			Company: "Co" + itoaT(i), Role: "Analyst", Status: "applied", ResumeVersionID: "ver_1",
			NextAction: "发邮件跟进", NextActionAt: "2026-11-20",
		}); err != nil {
			t.Fatal(err)
		}
	}
	cl, _ = svc.Checklist("acc_cl")
	if cl.Total != 3 || cl.Applied != 3 {
		t.Fatalf("计数错误: %+v", cl)
	}
	for _, it := range cl.Items {
		if !it.Done {
			t.Fatalf("三项完成后 checklist 应全绿: %+v", it)
		}
	}
	if cl.NextHint == "" {
		t.Fatal("必须有 next hint")
	}
	// Home 在全部就绪时把 checklist 挂到主 CTA
	if _, err := svc.CreateBrag("acc_cl", BragRequest{Text: "投递前先把 3 条证据写进简历"}); err != nil {
		t.Fatal(err)
	}
	_, _ = svc.SaveEducation("acc_cl", EducationDetails{RelevantCoursework: []string{"数据库"}})
	_, _ = st.DB.Exec(`INSERT INTO interview_sessions (id,account_id,mode,type,state,q_total,q_index,created_at,updated_at)
		VALUES('iv_cl','acc_cl','drill','mini','reported',6,6,'2026-11-01T00:00:00Z','2026-11-01T00:00:00Z')`)
	_, _ = svc.Resolve("acc_cl", "Data Analytics")
	home, err := svc.Home("acc_cl")
	if err != nil {
		t.Fatal(err)
	}
	if home.NextAction.Kind != "apply_checklist" {
		t.Fatalf("应进入 apply_checklist，得到 %s", home.NextAction.Kind)
	}
	if len(home.NextAction.Checklist) != 4 || home.Apply == nil {
		t.Fatalf("主 CTA 应带 checklist: %+v", home.NextAction)
	}
}

func TestApplicationStatusesSummary(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	onboard(t, svc, "acc_sum")
	for i, stt := range []string{"applied", "interviewing", "offer", "rejected"} {
		if _, err := svc.CreateApplication("acc_sum", ApplicationInput{
			Company: "C" + itoaT(i), Status: stt,
		}); err != nil {
			t.Fatal(err)
		}
	}
	cl, _ := svc.Checklist("acc_sum")
	if cl.Applied != 4 || cl.Interviewing != 2 || cl.Offers != 1 {
		t.Fatalf("状态汇总错误: %+v", cl)
	}
}

func strPtr(s string) *string { return &s }

func mustApps(t *testing.T, svc *Service, acc string) []Application {
	t.Helper()
	items, err := svc.ListApplications(acc)
	if err != nil {
		t.Fatal(err)
	}
	return items
}
