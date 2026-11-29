// seed.go — Demo tenant 种子（09 §3.7）：1 所假学校 / 4 个专业 / 200 个假学生 /
// 8 条路径 / 6 个活动。口径：全部虚构，schools.settings_json.demo=true，页面必须标 demo。
// 幂等：kv 标记 seed_student_demo_v1；重复启动零写入。
package student

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// DemoSchoolID Demo 学校 id（固定，便于演示脚本与 QA 断言）。
const DemoSchoolID = "demo_school"

// DemoAdminToken Demo 学校管理员 token（仅 demo；真实环境用随机 token + 后台发放）。
const DemoAdminToken = "demo-school-admin-token"

// DemoAdminEmail Demo 学校管理员邮箱。
const DemoAdminEmail = "career.center@demo.edu"

const seedMarker = "seed_student_demo_v1"

// SeedDemo 写入 demo tenant（幂等）。
func SeedDemo(db *sql.DB) (string, error) {
	var v string
	if err := db.QueryRow(`SELECT value FROM kv WHERE key=?`, seedMarker).Scan(&v); err == nil && v != "" {
		return "skipped (already seeded)", nil
	}
	now := time.Now()
	nowStr := now.UTC().Format(time.RFC3339)
	tx, err := db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	// 1) 学校 + cohort
	settings, _ := json.Marshal(map[string]any{
		"demo": true, "term": "Fall 2026", "source": "seed_v1",
		"disclaimer": "demo 数据，非真实统计；不得用于对外宣传",
	})
	if _, err := tx.Exec(`INSERT INTO schools (id,name,domain,logo_url,settings_json,created_at)
		VALUES(?,?,?,?,?,?)
		ON CONFLICT(id) DO NOTHING`,
		DemoSchoolID, "Cascadia State University (Demo)", "demo.edu", "", string(settings), nowStr); err != nil {
		return "", err
	}
	for _, c := range []struct {
		id, name, term string
		grad           int
	}{
		{"cohort_demo_2027", "Class of 2027", "Fall 2026", 2027},
		{"cohort_demo_2028", "Class of 2028", "Fall 2026", 2028},
	} {
		if _, err := tx.Exec(`INSERT INTO cohorts (id,school_id,name,term,graduation_year,created_at)
			VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`,
			c.id, DemoSchoolID, c.name, c.term, c.grad, nowStr); err != nil {
			return "", err
		}
	}
	// 2) Console 管理员（token 只存 hash）
	if _, err := tx.Exec(`INSERT INTO school_admins (id,school_id,email,display_name,token_hash,role,created_at)
		VALUES(?,?,?,?,?,?,?) ON CONFLICT(token_hash) DO NOTHING`,
		"sa_demo", DemoSchoolID, DemoAdminEmail, "Dana Reed (Demo)", hashToken(DemoAdminToken), "admin", nowStr); err != nil {
		return "", err
	}

	// 3) 8 条本校路径（Info Systems / Data Science / CS，含一条样本不足的 Biology）
	paths := []struct {
		id       string
		major    string
		dir      string
		title    string
		sample   int
		src      string
		conf     string
		miles    []Milestone
		courses  []string
		activity []string
	}{
		{"ap_demo_is_da", "Information Systems", "Data Analytics", "IS → 数据分析（本校路径）", 12, "school_survey", "high",
			[]Milestone{
				{Year: 1, Semester: "2024 秋", Action: "上 Database Management + 拿到 A", Evidence: "课程项目：用 SQL 做一份校园数据看板", Kind: "core", Source: "school_survey", DeadlineKind: "semester_window"},
				{Year: 2, Semester: "2025 秋", Action: "参加 48h 数据分析比赛", Evidence: "团队 3 人 / 你负责 SQL / 排名前 10", Kind: "core", Source: "school_survey", DeadlineKind: "semester_window"},
				{Year: 3, Semester: "2026 秋", Action: "投 3 家本地公司 Data Analyst 实习", Evidence: "每岗一版简历 + 面试复盘", Kind: "internship", Source: "school_survey", DeadlineKind: "semester_window"},
			},
			[]string{"Database Management", "Business Analytics", "Statistics", "Data Visualization", "Python for Business", "Systems Analysis"},
			[]string{"数据分析比赛", "商业分析社团", "课程数据项目"}},
		{"ap_demo_is_itc", "Information Systems", "IT Consulting", "IS → IT 咨询（本校路径）", 9, "school_survey", "mid",
			[]Milestone{
				{Year: 2, Semester: "2025 春", Action: "加入咨询案例赛队伍", Evidence: "案例名 / 你的模块 / 名次", Kind: "core", Source: "school_survey", DeadlineKind: "semester_window"},
				{Year: 3, Semester: "2026 秋", Action: "申请 IT Advisory 实习", Evidence: "2 个 STAR 故事 + 1 份咨询风格简历", Kind: "internship", Source: "school_survey", DeadlineKind: "semester_window"},
			},
			[]string{"Systems Analysis", "Management Information Systems", "Operations Management", "Business Analytics", "Project Management", "Statistics"},
			[]string{"咨询案例赛", "商业社团", "企业参访"}},
		{"ap_demo_is_po", "Information Systems", "Product Ops", "IS → 产品运营（本校路径）", 10, "school_survey", "mid",
			[]Milestone{
				{Year: 2, Semester: "2025 秋", Action: "做一个小产品项目并上线", Evidence: "上线链接 + 用户数 + 你负责的模块", Kind: "core", Source: "school_survey", DeadlineKind: "semester_window"},
				{Year: 3, Semester: "2026 秋", Action: "申请 Product Ops / APM 实习", Evidence: "PRD 一份 + 数据分析一份", Kind: "internship", Source: "school_survey", DeadlineKind: "semester_window"},
			},
			[]string{"Product Management", "Project Management", "HCI", "Database Management", "Statistics", "Business Analytics"},
			[]string{"校园产品项目", "创业比赛", "学生组织"}},
		{"ap_demo_is_ba", "Information Systems", "Business Analyst", "IS → 商业分析（本校路径）", 6, "alumni_opt_in", "low",
			[]Milestone{
				{Year: 2, Semester: "2025 春", Action: "把一门课的流程作业做成案例分析", Evidence: "流程前后对比 + 数字", Kind: "core", Source: "alumni_opt_in", DeadlineKind: "semester_window"},
			},
			[]string{"Business Process Management", "Data Modeling", "Accounting Information Systems", "Statistics", "Database Management", "Project Management"},
			[]string{"流程优化项目", "ERP 课程项目", "学生组织运营"}},
		{"ap_demo_ds_da", "Data Science", "Data Analytics", "DS → 数据分析（本校路径）", 18, "school_survey", "high",
			[]Milestone{
				{Year: 1, Semester: "2024 秋", Action: "Statistical Inference + Python 打底", Evidence: "课程项目：一份可复现分析", Kind: "core", Source: "school_survey", DeadlineKind: "semester_window"},
				{Year: 2, Semester: "2025 秋", Action: "做一个 A/B 分析项目", Evidence: "假设/样本/结论 + 可视化", Kind: "core", Source: "school_survey", DeadlineKind: "semester_window"},
				{Year: 3, Semester: "2026 秋", Action: "申请 Data Analyst / Product Analyst 实习", Evidence: "作品集 2 个项目", Kind: "internship", Source: "school_survey", DeadlineKind: "semester_window"},
			},
			[]string{"Statistical Inference", "Machine Learning", "Data Visualization", "Database Systems", "Experimentation", "Python"},
			[]string{"Kaggle 竞赛", "数据社团", "课程分析项目"}},
		{"ap_demo_ds_ml", "Data Science", "Machine Learning", "DS → 机器学习（本校路径）", 14, "school_survey", "mid",
			[]Milestone{
				{Year: 2, Semester: "2025 春", Action: "复现一篇论文 + 写实验记录", Evidence: "仓库链接 + 指标对比", Kind: "core", Source: "school_survey", DeadlineKind: "semester_window"},
				{Year: 3, Semester: "2026 秋", Action: "申请 ML / Research 实习", Evidence: "1 个训练项目 + 1 篇技术笔记", Kind: "internship", Source: "school_survey", DeadlineKind: "semester_window"},
			},
			[]string{"Machine Learning", "Deep Learning", "Optimization", "Statistical Inference", "Database Systems", "Python"},
			[]string{"Kaggle", "实验室研究", "论文复现"}},
		{"ap_demo_cs_swe", "Computer Science", "Software Engineering", "CS → SWE（本校路径）", 22, "school_survey", "high",
			[]Milestone{
				{Year: 1, Semester: "2024 秋", Action: "Data Structures + 第一个完整项目", Evidence: "GitHub 仓库 + README", Kind: "core", Source: "school_survey", DeadlineKind: "semester_window"},
				{Year: 2, Semester: "2025 秋", Action: "参加 1 次 Hackathon / 开源贡献", Evidence: "项目链接 / PR 数 / 名次", Kind: "core", Source: "school_survey", DeadlineKind: "semester_window"},
				{Year: 3, Semester: "2026 秋", Action: "投 SWE 实习（每周 3 个定制简历）", Evidence: "投递清单 + 面试复盘", Kind: "internship", Source: "school_survey", DeadlineKind: "semester_window"},
			},
			[]string{"Data Structures", "Algorithms", "Operating Systems", "Database Systems", "Computer Networks", "Software Engineering"},
			[]string{"Hackathon", "开源贡献", "课程项目"}},
		{"ap_demo_cs_data", "Computer Science", "Data / ML Engineering", "CS → 数据工程（本校路径）", 16, "school_survey", "mid",
			[]Milestone{
				{Year: 2, Semester: "2025 春", Action: "搭一条自己的数据 pipeline", Evidence: "仓库 + 处理数据量 + 延迟", Kind: "core", Source: "school_survey", DeadlineKind: "semester_window"},
				{Year: 3, Semester: "2026 秋", Action: "申请 Data Engineer 实习", Evidence: "1 个 pipeline 项目 + 1 个 SQL 优化案例", Kind: "internship", Source: "school_survey", DeadlineKind: "semester_window"},
			},
			[]string{"Database Systems", "Distributed Systems", "Data Engineering", "Machine Learning", "Algorithms", "Python"},
			[]string{"数据管道项目", "开源数据工具", "实习"}},
		{"ap_demo_bio_low", "Biology", "Research / Lab", "Bio → 实验室（样本不足示例）", 6, "alumni_opt_in", "low",
			[]Milestone{
				{Year: 2, Semester: "2025 秋", Action: "进实验室做 RA", Evidence: "实验技能清单 + 项目产出", Kind: "core", Source: "alumni_opt_in", DeadlineKind: "semester_window"},
			},
			[]string{"Molecular Biology", "Genetics", "Biochemistry", "Statistics", "Physiology", "Bioinformatics"},
			[]string{"实验室研究助理", "iGEM", "生物社团"}},
	}
	for _, p := range paths {
		ms, _ := json.Marshal(p.miles)
		cs, _ := json.Marshal(p.courses)
		as, _ := json.Marshal(p.activity)
		if _, err := tx.Exec(`INSERT INTO alumni_paths
			(id,school_id,major,direction,title,sample_size,year_from,year_to,source,confidence,
			 milestones_json,courses_json,activities_json,employers_json,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,'[]',?)
			ON CONFLICT(id) DO NOTHING`,
			p.id, DemoSchoolID, p.major, p.dir, p.title, p.sample, 2023, 2026, p.src, p.conf,
			string(ms), string(cs), string(as), nowStr); err != nil {
			return "", err
		}
	}

	// 4) 6 个学校活动（published；deadline 相对今天）
	acts := []struct {
		title, typ string
		days       int
		evidence   []string
	}{
		{"Fall Career Fair（Demo）", "career_fair", 21, []string{"投了几家", "拿到几个名片/二维码", "当天最强的一段自我介绍"}},
		{"48h Data Challenge（Demo）", "competition", 35, []string{"团队人数", "你的角色", "排名/数据集规模"}},
		{"Resume Clinic（Demo）", "workshop", 10, []string{"改了哪 3 条 bullet", "前后对比"}},
		{"Alumni Panel: 数据分析（Demo）", "career_fair", 14, []string{"问了哪 2 个问题", "加到了谁的联系方式"}},
		{"Case Competition Bootcamp（Demo）", "competition", 45, []string{"案例题目", "你的模块", "名次"}},
		{"Volunteer Day（Demo）", "volunteer", 60, []string{"服务时长", "你负责的事", "影响人数"}},
	}
	for i, a := range acts {
		ev, _ := json.Marshal(a.evidence)
		dl := now.AddDate(0, 0, a.days).Format("2006-01-02")
		if _, err := tx.Exec(`INSERT INTO activity_opportunities
			(id,school_id,title,type,deadline,tags_json,evidence_template_json,source,status,created_at)
			VALUES(?,?,?,?,?,'[]',?,?, 'published',?) ON CONFLICT(id) DO NOTHING`,
			fmt.Sprintf("ao_demo_%d", i+1), DemoSchoolID, a.title, a.typ, dl, string(ev), "seed", nowStr); err != nil {
			return "", err
		}
	}

	// 5) 200 个假学生（确定性伪随机；无真实 PII）
	majors := []string{"Information Systems", "Data Science", "Computer Science", "Business Analytics"}
	grades := []int{2027, 2028, 2029}
	bragTexts := []string{
		"SQL 课程项目：用 12 万行校园数据做了出勤看板，发现周三缺勤率最高",
		"48h 数据分析比赛，3 人队，我负责清洗和建模，排名前 10",
		"社团招新：设计海报 + 线上投放，报名人数从 40 涨到 96",
		"Hackathon 做了个课程表工具，2 天 180 个用户",
		"给教授做 RA，清洗 3000 条问卷数据，写了 Python 脚本",
		"商业案例赛：负责财务模型，队伍进决赛",
		"志愿活动：每周 2 小时教高中生 Python，坚持 8 周",
		"学生会运营：把活动报名流程从 3 步压到 2 步，转化 +18%",
	}
	stmtAcc, err := tx.Prepare(`INSERT INTO accounts (id,email,pass_hash,display_name,banned,created_at,updated_at,device_id)
		VALUES(?,?,'',?,0,?,?,?) ON CONFLICT(email) DO NOTHING`)
	if err != nil {
		return "", err
	}
	defer stmtAcc.Close()
	stmtProf, err := tx.Prepare(`INSERT INTO student_profiles
		(account_id,school_id,cohort_id,major,degree,grad_term,grad_year,is_international,target_direction,
		 visibility,account_mode,consent_version,onboarded_at,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(account_id) DO NOTHING`)
	if err != nil {
		return "", err
	}
	defer stmtProf.Close()
	stmtMem, err := tx.Prepare(`INSERT INTO school_memberships (id,account_id,school_id,cohort_id,role,status,created_at)
		VALUES(?,?,?,?,?,?,?) ON CONFLICT(account_id,school_id) DO NOTHING`)
	if err != nil {
		return "", err
	}
	defer stmtMem.Close()
	stmtBrag, err := tx.Prepare(`INSERT INTO work_events
		(id,account_id,occurred_at,captured_at,transcript_text,organized_json,tags,evidence_ptr,sensitive_level,
		 dedup_hash,status,origin,origin_ref,created_at,student_tags_json,evidence_json,visibility)
		VALUES(?,?,?,?,'','','[]','','normal',?,'active','capture','',?,'[]','{}','private')`)
	if err != nil {
		return "", err
	}
	defer stmtBrag.Close()
	stmtResume, err := tx.Prepare(`INSERT INTO resume_history
		(id,account_id,dig_id,source,parent_id,full_text,text_hash,scores,score_card,created_at,education_details_json)
		VALUES(?,?,'','student_manual','',?,?,'','',?,?)`)
	if err != nil {
		return "", err
	}
	defer stmtResume.Close()
	stmtEvent, err := tx.Prepare(`INSERT INTO student_events (id,account_id,school_id,name,props_json,occurred_at)
		VALUES(?,?,?,?,?,?)`)
	if err != nil {
		return "", err
	}
	defer stmtEvent.Close()

	rnd := newLCG(20261110)
	activated := 0
	for i := 1; i <= 200; i++ {
		accID := fmt.Sprintf("acc_demo_%03d", i)
		email := fmt.Sprintf("student%03d@demo.edu", i)
		created := now.AddDate(0, 0, -60+i%30)
		if _, err := stmtAcc.Exec(accID, email, fmt.Sprintf("Demo Student %03d", i),
			created.UTC().Format(time.RFC3339), created.UTC().Format(time.RFC3339), "demo-device-"+fmt.Sprintf("%03d", i)); err != nil {
			return "", err
		}
		major := majors[i%len(majors)]
		grad := grades[i%len(grades)]
		onboarded := i%10 != 0 // 180/200 完成 onboarding
		dir := ""
		if onboarded && rnd.next()%10 >= 4 { // 方向确定率约 60%（用 rnd 而不是 i%3，避免与专业轮转相关）
			preset, ok := PresetFor(major)
			if !ok || len(preset.Directions) == 0 {
				preset = genericPreset
			}
			dir = preset.Directions[i%len(preset.Directions)].Title
		}
		onboardedAt := ""
		if onboarded {
			activated++
			onboardedAt = created.UTC().Format(time.RFC3339)
		}
		international := 0
		if i%4 == 0 {
			international = 1
		}
		cohort := "cohort_demo_2027"
		if grad == 2028 {
			cohort = "cohort_demo_2028"
		}
		vlevel := 0
		if i%25 != 0 {
			vlevel = 1
		}
		if _, err := stmtProf.Exec(accID, DemoSchoolID, cohort, major, "BS", "Spring", grad, international, dir,
			"cohort_aggregate", "student", DemoConsentForSeed, onboardedAt, created.UTC().Format(time.RFC3339),
			created.UTC().Format(time.RFC3339)); err != nil {
			return "", err
		}
		_, _ = tx.Exec(`UPDATE student_profiles SET verification_level=?, verified_email=?, verified_at=? WHERE account_id=?`,
			vlevel, map[bool]string{true: email, false: ""}[vlevel == 1], map[bool]string{true: created.UTC().Format(time.RFC3339), false: ""}[vlevel == 1], accID)
		if _, err := stmtMem.Exec("mem_"+accID, accID, DemoSchoolID, cohort, "student", "active",
			created.UTC().Format(time.RFC3339)); err != nil {
			return "", err
		}
		if !onboarded {
			continue
		}
		// brags：0–5 条，越靠后的学生越活跃（模拟风险分层）
		nBrag := int(rnd.next() % 6)
		if i%7 == 0 {
			nBrag = 0
		}
		for b := 0; b < nBrag; b++ {
			day := now.AddDate(0, 0, -(int(rnd.next()%28)+1))
			text := bragTexts[int(rnd.next())%len(bragTexts)]
			hash := hashToken(fmt.Sprintf("%s|%d|%s", accID, b, text))[:16]
			if _, err := stmtBrag.Exec(fmt.Sprintf("we_%s_%d", accID, b), accID, day.Format("2006-01-02"),
				day.UTC().Format(time.RFC3339), hash, day.UTC().Format(time.RFC3339)); err != nil {
				return "", err
			}
			if _, err := stmtEvent.Exec(fmt.Sprintf("ev_%s_b%d", accID, b), accID, DemoSchoolID, "student_brag_created",
				`{"chars":40,"source":"seed"}`, day.UTC().Format(time.RFC3339)); err != nil {
				return "", err
			}
		}
		// 简历完成率约 50%（rnd 决定，避免 i%2 与 majors[i%4] 相关）
		if rnd.next()%2 == 0 {
			day := now.AddDate(0, 0, -(int(rnd.next()%20) + 1))
			if _, err := stmtResume.Exec("ver_"+accID, accID, "Demo student resume (seed)",
				hashToken(accID+"|resume")[:12], day.UTC().Format(time.RFC3339), ""); err != nil {
				return "", err
			}
			_, _ = stmtEvent.Exec("ev_"+accID+"_resume", accID, DemoSchoolID, "student_resume_education_saved",
				`{"courses":6,"source":"seed"}`, day.UTC().Format(time.RFC3339))
		}
		// 面试完成率约 30%（复用 interview_sessions；state=reported 才计入）
		if rnd.next()%10 < 3 {
			day := now.AddDate(0, 0, -(int(rnd.next()%20) + 1))
			if _, err := tx.Exec(`INSERT INTO interview_sessions
				(id,account_id,mode,type,state,q_total,q_index,created_at,updated_at,seat)
				VALUES(?,?,'drill','mini','reported',6,6,?,?,'dean')`,
				"iv_"+accID, accID, day.UTC().Format(time.RFC3339), day.UTC().Format(time.RFC3339)); err != nil {
				return "", err
			}
		}
		// 激活事件
		if _, err := stmtEvent.Exec("ev_"+accID+"_onb", accID, DemoSchoolID, "student_onboarded",
			`{"major":"seed"}`, created.UTC().Format(time.RFC3339)); err != nil {
			return "", err
		}
	}
	// 低样本专业（Biology 只有 3 个学生，用于「样本不足」演示）
	for i := 1; i <= 3; i++ {
		accID := fmt.Sprintf("acc_demo_bio_%02d", i)
		if _, err := stmtAcc.Exec(accID, fmt.Sprintf("bio%02d@demo.edu", i), fmt.Sprintf("Bio Demo %02d", i),
			nowStr, nowStr, "demo-bio-"+fmt.Sprintf("%02d", i)); err != nil {
			return "", err
		}
		if _, err := stmtProf.Exec(accID, DemoSchoolID, "cohort_demo_2027", "Biology", "BS", "Spring", 2027, 0, "",
			"cohort_aggregate", "student", DemoConsentForSeed, nowStr, nowStr, nowStr); err != nil {
			return "", err
		}
		if _, err := tx.Exec(`UPDATE student_profiles SET verification_level=1, verified_email=?, verified_at=? WHERE account_id=?`,
			fmt.Sprintf("bio%02d@demo.edu", i), nowStr, accID); err != nil {
			return "", err
		}
	}

	// 6) 校园/社团 code（W1-01 直达学生模式 + Pro 天数；演示用固定 code）
	for _, cp := range []struct {
		id, kind, name, code string
		days                 int
	}{
		{"cp_crew_2026", "campus_crew", "Campus Crew 2026 Fall（Demo）", "CREW2026", 90},
		{"cp_dataclub", "org_code", "Data Club（Demo 社团）", "DATACLUB30", 30},
	} {
		if _, err := tx.Exec(`INSERT INTO campus_programs (id,kind,name,code,school_id,pro_days,seats,status,created_at)
			VALUES(?,?,?,?,?,?,100,'active',?) ON CONFLICT(id) DO NOTHING`,
			cp.id, cp.kind, cp.name, cp.code, DemoSchoolID, cp.days, nowStr); err != nil {
			return "", err
		}
	}

	if _, err := tx.Exec(`INSERT INTO kv (key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		seedMarker, nowStr); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return fmt.Sprintf("seeded: school=%s students=203 paths=9 activities=6 admin=%s", DemoSchoolID, DemoAdminEmail), nil
}

// DemoConsentForSeed demo 学生同意的隐私版本。
const DemoConsentForSeed = "2026-11-student-v1"

// SeedDemoSkip 判断是否已种（供启动日志）。
func SeedDemoStatus(db *sql.DB) string {
	var v string
	if err := db.QueryRow(`SELECT value FROM kv WHERE key=?`, seedMarker).Scan(&v); err == nil && v != "" {
		return "seeded@" + v
	}
	return "empty"
}

// LCG 确定性伪随机（demo seed 可复现，测试稳定）。
type lcg struct{ s uint64 }

func newLCG(seed uint64) *lcg { return &lcg{s: seed} }

func (l *lcg) next() uint64 {
	l.s = l.s*6364136223846793005 + 1442695040888963407
	return (l.s >> 33) & 0x7fffffff
}

var _ = strings.TrimSpace
