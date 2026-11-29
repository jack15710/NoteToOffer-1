// Package deepdig 深挖域：一次深挖两把火（S11 主产出 + S12 JD 解码/市场校准）。
// 原子纪律：创建即扣额（事务）；两火产物整段落库（gap/方向卡/位置分/简历版本）；
// 失败只标记 state=failed，不留半写业务态。断点续跑：GET /state 返回当前阶段。
// 付费墙门控（v10）：免费=两版简历每节前 2 条可见；basic=版本A全量+导出；pro=全量。
package deepdig

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/jsonflex"
	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/roundtable"
	"pivotpath/server/internal/score"
	"pivotpath/server/internal/store"
	"pivotpath/server/internal/trace"
)

/* ---------- 结构定义（与 S11/S12 槽位 schema 一一对应） ---------- */

// Fire1 S11 产出
// v3.10.0（PRD v1.4）：新增 Segments（逐块体检·交互确认层燃料）、Benchmark（四态基准）、
// ScoreCards（双基准分评分依据卡·R12 无依据不入账）。
type Fire1 struct {
	Fingerprint struct {
		Skills       []string `json:"skills"`
		Achievements []string `json:"achievements"`
		Experience   []string `json:"experience"`
	} `json:"fingerprint"`
	Scores struct {
		Resume  float64 `json:"resume"`
		Ability float64 `json:"ability"`
	} `json:"scores"`
	ScoreCards struct {
		Resume  *score.ScoreCard `json:"resume"`
		Ability *score.ScoreCard `json:"ability"`
	} `json:"score_cards"`
	Segments  []SegmentLLM    `json:"segments"`
	Benchmark []BenchmarkItem `json:"benchmark"`
	Position  struct {
		Percentile float64 `json:"percentile"`
		Wording    string  `json:"wording"`
		Pool       string  `json:"pool"`
	} `json:"position"`
	Directions []struct {
		Title        string   `json:"title"`
		Why          string   `json:"why"`
		PoolPosition string   `json:"pool_position"`
		Gaps         []string `json:"gaps"`
		Underrated   string   `json:"underrated"`
		// v3.6 钱途主线（旧版 S3_R1 资产回迁，增量字段——iOS 不识别时静默忽略）
		DimensionScores    *DimensionScores `json:"dimension_scores,omitempty"`     // 五维（可迁移/需求/友好/天花板/薪资匹配）
		Evidence           []DirectionEv    `json:"evidence,omitempty"`             // 素材原文逐字证据（服务端硬闸校验）
		SalaryEstimate     *SalaryEstimate  `json:"salary_estimate,omitempty"`      // 该方向薪资估算（entry/median/note）
		ExpectedScoreRange []float64        `json:"expected_score_range,omitempty"` // 补齐后可达分区间（对账承诺）
		// v3.8 投递动线：招聘网站真实岗位搜索词（iOS 去投递入口直连职位列表的参数）
		JobKeywords []string `json:"job_keywords,omitempty"`
	} `json:"directions"`
	UnderratedThings []string `json:"underrated_things"`
	GapItems         []struct {
		Title          string  `json:"title"`
		Desc           string  `json:"desc"`
		Priority       string  `json:"priority"`
		ConfidenceGain float64 `json:"confidence_gain"`
		// v3.6 对账纪律：这个 confidence_gain 从素材哪处证据得出（旧版 reconciliation 资产回迁）
		Reconciliation string `json:"reconciliation,omitempty"`
	} `json:"gap_items"`
	ResumeA        ResumeDoc `json:"resume_a"`
	ResumeB        ResumeDoc `json:"resume_b"`
	VersionCompare []struct {
		Bullet string `json:"bullet"`
		A      string `json:"a"`
		B      string `json:"b"`
	} `json:"version_compare"`
	FirstBatchQuestions []string `json:"first_batch_questions"`
	// v5.2 S11 v3 合并版
	Seats []struct {
		Seat     string `json:"seat"`
		Verdict  string `json:"verdict"`
		TierNote string `json:"tier_note"`
		Points   []struct {
			Kind              string `json:"kind"`
			Text              string `json:"text"`
			Anchor            string `json:"anchor"`
			ContradictionType string `json:"contradiction_type"`
		} `json:"points"`
	} `json:"seats"`
	VerdictLine struct {
		Level  string `json:"level"`
		Reason string `json:"reason"`
	} `json:"verdict_line"`
	MergedQuestions []struct {
		Question    string   `json:"question"`
		Roles       []string `json:"roles"`
		Anchor      string   `json:"anchor"`
		Priority    string   `json:"priority"`
		StandardRef string   `json:"standard_ref"`
	} `json:"merged_questions"`
}

// ResumeDoc 简历文档
// ResumeSection 简历分节（S11/S27 输出契约：对象数组 {title, items}）
type ResumeSection struct {
	Title string   `json:"title"`
	Items []string `json:"items"`
}

type ResumeDoc struct {
	Sections   []ResumeSection `json:"sections"`
	FullText   string          `json:"full_text"`
	UnlockNote string          `json:"unlock_note,omitempty"`
}

// UnmarshalJSON 宽容解析（v3.10.1 QA 实证修复）：glm-5.3 曾把 sections 输出成
// 字符串数组（节标题列表）导致整单 JSON 解析失败、连修复二发两轮同栽。
// 此处降级兼容：字符串数组 → {title: s, items: []} 节壳（full_text 仍在，
// App 端全文可看；分节条目为空是可接受降级，正路由提示词 v4.1 结构写死保证）。
func (d *ResumeDoc) UnmarshalJSON(b []byte) error {
	type plain ResumeDoc
	var p plain
	if err := json.Unmarshal(b, &p); err == nil {
		*d = ResumeDoc(p)
		return nil
	}
	var probe struct {
		Sections   json.RawMessage `json:"sections"`
		FullText   string          `json:"full_text"`
		UnlockNote string          `json:"unlock_note"`
	}
	if err := json.Unmarshal(b, &probe); err != nil {
		return err
	}
	var strSects []string
	if err := json.Unmarshal(probe.Sections, &strSects); err != nil {
		return fmt.Errorf("sections 既非 [{title,items}] 也非 [string]：%w", err)
	}
	secs := make([]ResumeSection, 0, len(strSects))
	for _, s := range strSects {
		secs = append(secs, ResumeSection{Title: s, Items: []string{}})
	}
	d.Sections, d.FullText, d.UnlockNote = secs, probe.FullText, probe.UnlockNote
	return nil
}

// DimensionScores 五维方向评分（旧版 S3_R1/F2 资产回迁；0-100，彼此可区分、禁止讨好型全高）
type DimensionScores struct {
	SkillTransfer float64 `json:"skill_transfer"` // 技能可迁移度
	MarketDemand  float64 `json:"market_demand"`  // 市场需求度
	EntryEase     float64 `json:"entry_ease"`     // 入行友好度
	GrowthCeiling float64 `json:"growth_ceiling"` // 成长天花板
	SalaryFit     float64 `json:"salary_fit"`     // 薪资匹配度
}

// Average 五维均分（v3.13.0 FR-A：各方向匹配分的 raw 估计量——出分口平滑用，n=5）
func (d DimensionScores) Average() float64 {
	return (d.SkillTransfer + d.MarketDemand + d.EntryEase + d.GrowthCeiling + d.SalaryFit) / 5
}

// DirectionEv 方向证据（quote 必须是素材原文逐字连续片段；服务端硬闸校验不过则丢弃）
type DirectionEv struct {
	Quote    string `json:"quote"`
	Source   string `json:"source"`
	Supports string `json:"supports"` // 五维字段名之一
}

// SegmentLLM v3.10.0：S11 逐块体检卡（FR1 输出 A——交互确认层 P2 的数据源）
type SegmentLLM struct {
	Quote           string   `json:"quote"`
	Verdict         string   `json:"verdict"`
	Issues          []string `json:"issues"`
	Suggestion      string   `json:"suggestion"`
	Question        string   `json:"question"`
	SuggestionClass string   `json:"suggestion_class"` // safe | gap
	DefaultAction   string   `json:"default_action"`   // safe→adopted；gap→none
}

// BenchmarkItem v3.10.0：行业基准对照四态（FR1 输出 B：have/unwritten/gap/terminology 分开单列）
type BenchmarkItem struct {
	Topic    string `json:"topic"`
	State    string `json:"state"` // have | unwritten | gap | terminology
	Evidence string `json:"evidence"`
	Action   string `json:"action"`
}

// SegmentRow interact_segments 权威行（交互确认层视图/账本计算用）
type SegmentRow struct {
	ID            string
	Seq           int
	Quote         string
	Verdict       string
	Issues        []string
	Suggestion    string
	Question      string
	Class         string // safe | gap
	DefaultAction string
	Status        string // pending | adopted | edited | rejected
	EditedText    string
	ClaimID       string
}

// SalaryEstimate 方向薪资估算（城市口径写在 note；素材没给城市按一线/新一线混合口径并注明【推断】）
type SalaryEstimate struct {
	Entry  string `json:"entry"`  // 入门期区间（如 12-16K/月）
	Median string `json:"median"` // 中位区间
	Note   string `json:"note"`   // 城市与口径假设
}

// Fire2 S12 产出
type Fire2 struct {
	JDDecode struct {
		Surface []string `json:"surface"`
		Real    []struct {
			JDSays        string `json:"jd_says"`
			ActuallyWants string `json:"actually_wants"`
			Why           string `json:"why"`
		} `json:"real"`
		Latent []string `json:"latent"`
	} `json:"jd_decode"`
	ItemGrades []struct {
		Item  string `json:"item"`
		Grade string `json:"grade"` // green|gray|gold|red
		Note  string `json:"note"`
	} `json:"item_grades"`
	PainCard struct {
		WhyHiring   string `json:"why_hiring"`
		TeamContext string `json:"team_context"`
	} `json:"pain_card"`
	CoverageMap []struct {
		Area   string `json:"area"`
		Status string `json:"status"` // green|yellow|red
		Detail string `json:"detail"`
	} `json:"coverage_map"`
	PredictionList []struct {
		Question    string `json:"question"`
		Probability string `json:"probability"`
		Struck      bool   `json:"struck"`
	} `json:"prediction_list"`
	MarketCalibration struct {
		Pool   string `json:"pool"`
		VsPool []struct {
			Dim       string `json:"dim"`
			You       string `json:"you"`
			PoolTop25 string `json:"pool_top25"`
		} `json:"vs_pool"`
	} `json:"market_calibration"`
	CampaignMaterial CampaignMaterial `json:"campaign_material"`
}

// CampaignMaterial 作战包素材（S12 附产出；M5 经 /api/campaign 按权益下发）
type CampaignMaterial struct {
	InterviewerProfile string           `json:"interviewer_profile"`
	Calendar14d        jsonflex.Strings `json:"calendar_14d"` // v9.14 形状容错（字符串或分组任务对象）
	Negotiation        string           `json:"negotiation"`
	CounterAsks        jsonflex.Strings `json:"counter_asks"` // v9.14 形状容错：字符串数组或按轮次分组对象
}

// Dig 深挖记录
type Dig struct {
	ID         string
	AccountID  string
	Mode       string
	State      string
	ResumeHash string
	CreatedAt  string
}

/* ---------- 错误 ---------- */

type dErr struct{ Code, Msg string }

func (e *dErr) Error() string { return e.Code + ": " + e.Msg }

func derr(code, msg string) error { return &dErr{Code: code, Msg: msg} }

// AsErr 提取业务错误码
func AsErr(e error) (code, msg string, ok bool) {
	if de, is := e.(*dErr); is {
		return de.Code, de.Msg, true
	}
	return "", "", false
}

/* ---------- Service ---------- */

// Service 深挖服务
type Service struct {
	DB        *sql.DB
	Cfg       *config.Manager
	LLM       *llm.Manager
	prog      *progTracker // v3.11.0 FR-B：进行中深挖的实时进度（内存态）
	expMu     sync.Mutex   // chars_expected 缓存锁
	expAt     time.Time
	expS11    int
	expS12    int
	expS11Set bool
	expS12Set bool
	// v4.0：圆桌评审域（S30 内嵌于 run()；交互记账与纪要组装归 roundtable 包）
	Roundtable *roundtable.Service
}

// New 构造
func New(db *sql.DB, cfg *config.Manager, llmM *llm.Manager) *Service {
	// v3.14.1 F5（自主研判带走）：服务启动即孤儿收敛——重启前 digging/fire1_done 的单
	// 内存进度已丢（progTracker 进程态），永远不会再有终态：iOS 轮询 8 分钟超时跳空、
	// 10 分钟开挖锁误伤复挖、1+1 侧永久转圈。启动时全部终态化为 failed（走 fail() 同款
	// B3 回补——dig_free 行删除，失败不烧免费额度），D1 重试动线（空载荷 start 复用重启）接管。
	if _, err := db.Exec(`UPDATE deep_digs SET state='failed', error='服务重启导致中断，请点重试（输入已保留）'
                WHERE id IN (SELECT id FROM deep_digs WHERE state IN ('digging','fire1_done'))`); err == nil {
		var refID string
		rows, qerr := db.Query(`SELECT id FROM deep_digs WHERE error='服务重启导致中断，请点重试（输入已保留）' AND state='failed'`)
		if qerr == nil {
			for rows.Next() {
				if rows.Scan(&refID) == nil {
					_, _ = db.Exec(`DELETE FROM ledger_entries WHERE kind='dig_free' AND ref_id=?`, refID)
				}
			}
			rows.Close()
		}
	}
	return &Service{DB: db, Cfg: cfg, LLM: llmM, prog: newProgTracker(), Roundtable: roundtable.New(db, cfg, llmM)}
}

// Start 校验 → 幂等（进行中单直接复用）→ 扣额（事务）→ 建记录 → 后台跑两火。
// tier: free|basic|pro（免费月 N 次；basic/pro 不限，仍记 ledger 供分析）。
// v3.11.0 PRD v1.5 FR-C：返回 alreadyRunning——同账号 10 分钟内已有进行中单时复用
// （不扣额、不建行、不起 goroutine——重复开挖不再重复扣免费额度）。
// v3.11.0 FR-D：开挖前查版本库 prior（重投三档判定注入 S11）。
func (s *Service) Start(accountID, tier, mode, resumeText, jdText, intent string) (digID string, reuse string, err error) {
	dd := s.Cfg.Server().DeepDig
	if mode != "resume_only" && mode != "jd_resume" {
		return "", "", derr("BAD_REQUEST", "mode 必须为 resume_only 或 jd_resume")
	}
	resumeText = strings.TrimSpace(resumeText)
	jdText = strings.TrimSpace(jdText)
	intent = strings.TrimSpace(intent)
	// v3.14.1 FR-D1：重试真重启（服务端半边）——空载荷 start + 存在 failed 单 →
	// 复用该单 inputs（mode/resume/jd/intent）重新开挖，不重复扣免费额度。
	// （iOS 侧 DigAnimationView retryStart 改为先 POST start 再轮询，形成「点了真有反应」闭环。）
	if resumeText == "" {
		if rid, ok := s.restartLatestFailed(accountID); ok {
			return rid, "", nil
		}
		// v5.0 hotfix（2026-11-08 实机走查）：真模型链路分钟级——客户端断连放弃后空文本重试时
		// 原单常仍在跑（未 failed）→ 复用进行中单让客户端续看（v3.11 FR-C 进行中复用语义贯通
		// 重试链），不再落到 ≥30 字校验误报「简历内容太短」。
		if exID, ok := s.runningDigWithin(accountID, 10*time.Minute); ok {
			return exID, "running", nil
		}
	}
	if n := len([]rune(resumeText)); n < dd.ResumeMinChars {
		return "", "", derr("BAD_REQUEST", fmt.Sprintf("简历内容太短（至少 %d 字）", dd.ResumeMinChars))
	}
	if n := len([]rune(resumeText)); n > dd.ResumeMaxChars {
		return "", "", derr("BAD_REQUEST", fmt.Sprintf("简历内容超长（上限 %d 字）", dd.ResumeMaxChars))
	}
	if mode == "jd_resume" {
		if n := len([]rune(jdText)); n < dd.JDMinChars {
			return "", "", derr("BAD_REQUEST", fmt.Sprintf("JD 内容太短（至少 %d 字）", dd.JDMinChars))
		}
		if n := len([]rune(jdText)); n > dd.JDMaxChars {
			return "", "", derr("BAD_REQUEST", fmt.Sprintf("JD 内容超长（上限 %d 字）", dd.JDMaxChars))
		}
	} else {
		jdText = ""
	}
	if len([]rune(intent)) > dd.IntentMaxChars {
		return "", "", derr("BAD_REQUEST", fmt.Sprintf("方向意向超长（上限 %d 字）", dd.IntentMaxChars))
	}

	// v3.11.0 FR-C 幂等：同账号 10 分钟内已有进行中单（digging/fire1_done）直接复用。
	// 返回键陷阱的根治：返回键重入/双击/切回再点开挖——都不再重复扣免费额度。
	if exID, ok := s.runningDigWithin(accountID, 10*time.Minute); ok {
		return exID, "running", nil // v4.2 F12.1：进行中复用（区分于同指纹复用）
	}

	// v4.0 §5.7/D7 防绕墙：同指纹简历重复 start 不扣新名额、直接复用已评结果
	//（服务端 fingerprint 判重，复用不收费；客户端 D7「查看那次纪要」卡片承接交互）。
	// v5.0 FR-50-26（06 §2.6）：阈值制取代 30 天窗口——exact-hash 命中保留原
	// reuse_kind="fingerprint"（qa_v420 回归底线），阈值命中返回新 "fingerprint_threshold"；
	// 两者客户端同走「拒绝双按钮」页（去改简历 / 查看报告，04 §4.2）。
	// 测试开关：关闭简历指纹复用/判重（PP_DISABLE_RESUME_FINGERPRINT=1；生产默认关闭该开关）。
	if os.Getenv("PP_DISABLE_RESUME_FINGERPRINT") == "1" {
		log.Printf("[deepdig] fingerprint disabled (test)")
	} else {
		if reusedID, reusedAt, ok := s.fingerprintReuseWithin(accountID, resumeText, 30*24*time.Hour); ok {
			log.Printf("[deepdig] 同指纹复用（30 天内）：%s（首评 %s）——不扣新名额，直接复用已评结果", reusedID, reusedAt)
			return reusedID, "fingerprint", nil
		}
		if hitID, ok := s.fingerprintThresholdHit(accountID, resumeText); ok {
			return hitID, "fingerprint_threshold", nil // 双按钮语义字段由 httpapi 层附（04 §4.2）
		}
	}

	id, _ := newID("dig")
	now := time.Now().UTC().Format(time.RFC3339)
	sum := sha256.Sum256([]byte(resumeText))
	hash := hex.EncodeToString(sum[:12])

	// 事务：扣额 + 建记录（原子）
	tx, err0 := s.DB.Begin()
	if err0 != nil {
		return "", "", derr("INTERNAL", err0.Error())
	}
	defer tx.Rollback()

	if tier == "free" {
		used, qerr := s.freeUsedThisMonth(tx, accountID)
		if qerr != nil {
			return "", "", derr("INTERNAL", qerr.Error())
		}
		if used >= dd.FreeMonthly {
			return "", "", derr("QUOTA_EXCEEDED", fmt.Sprintf("本月免费圆桌已用 %d/%d 份——再开新桌解锁决策层席位（pro 含不限次新圆桌）", used, dd.FreeMonthly))
		}
	}
	ledgerKind := "dig_paid"
	if tier == "free" {
		ledgerKind = "dig_free"
	}
	if _, lerr := tx.Exec(`INSERT INTO ledger_entries(account_id,kind,delta,balance_after,ref_id,note,created_at) VALUES(?,?,?,?,?,?,?)`,
		accountID, ledgerKind, 1, 0, id, "深挖 "+mode, now); lerr != nil {
		return "", "", derr("INTERNAL", lerr.Error())
	}
	if _, ierr := tx.Exec(`INSERT INTO deep_digs(id,account_id,mode,state,resume_text,jd_text,intent,resume_hash,created_at,updated_at)
                VALUES(?,?,?,?,?,?,?,?,?,?)`,
		id, accountID, mode, "digging", resumeText, jdText, intent, hash, now, now); ierr != nil {
		return "", "", derr("INTERNAL", ierr.Error())
	}
	if cerr := tx.Commit(); cerr != nil {
		return "", "", derr("INTERNAL", cerr.Error())
	}

	// v3.11.0 FR-D：重投三档判定（hash 命中→exact；行集合⊆→additive；否则 other）
	prior := s.lookupPrior(accountID, resumeText)

	// 后台跑（真实供应商异步流式，客户端轮询 /state；未绑定模型直接失败落 state）
	go s.run(id, accountID, mode, resumeText, jdText, intent, prior)
	return id, "", nil
}

// runningDigWithin 同账号 d 内的进行中单（digging|fire1_done）——幂等复用判定
func (s *Service) runningDigWithin(accountID string, d time.Duration) (string, bool) {
	cutoff := time.Now().UTC().Add(-d).Format(time.RFC3339)
	var id string
	err := s.DB.QueryRow(`SELECT id FROM deep_digs WHERE account_id=? AND state IN ('digging','fire1_done') AND created_at > ?
                ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID, cutoff).Scan(&id)
	if err == nil {
		return id, true
	}
	return "", false
}

// restartLatestFailed v3.14.1 FR-D1：最近 failed 单复用重开（空载荷重试动线）——
// 同 dig 记录重置 digging、复用原 inputs 重新跑；不新增 ledger 行（免费额度不二次扣，
// 原 dig_free 行随首次开挖已在库；再次失败由 fail() 的 B3 回补统一收口）。
func (s *Service) restartLatestFailed(accountID string) (string, bool) {
	var id, mode, resumeText, jdText, intent string
	err := s.DB.QueryRow(`SELECT id, mode, COALESCE(resume_text,''), COALESCE(jd_text,''), COALESCE(intent,'')
                FROM deep_digs WHERE account_id=? AND state='failed' ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).
		Scan(&id, &mode, &resumeText, &jdText, &intent)
	if err != nil || strings.TrimSpace(resumeText) == "" {
		return "", false
	}
	now := time.Now().UTC().Format(time.RFC3339)
	// 注意：error 列 NOT NULL——清空用 ''（SET error=NULL 会违反约束使 UPDATE 失败 → 重启静默不生效）
	if _, uerr := s.DB.Exec(`UPDATE deep_digs SET state='digging', error='', updated_at=? WHERE id=?`, now, id); uerr != nil {
		return "", false
	}
	prior := s.lookupPrior(accountID, resumeText)
	go s.run(id, accountID, mode, resumeText, jdText, intent, prior)
	return id, true
}

// s11Vars S11 调用变量（含 v3.11.0 FR-D prior 块——三处调用点同源：首调/R12 拒收重生成/硬缺口重生成）
func s11Vars(resume, intent, jd string, prior *priorInfo) map[string]string {
	return map[string]string{
		"resume": resume, "intent": intent, "jd": jd,
		"prior": priorDiscipline(prior),
		// v5.2 S11 v3 变量（manifest/profile/tier；manifest 先以简历原文承载，后续接弹药库）
		"manifest":     "resume:\n" + resume,
		"profile":      "主方向：" + intent,
		"tier":         "mid",
		"prior_scores": priorDiscipline(prior),
	}
}

// run 两火执行（每步整段落库 = checkpoint；失败标记 failed 不留半写）
// v3.5.2：一次深挖 = 一条数据动线（S11 主产出 + 落库检查点 + S12 方向卡同挂；
// 后台「数据动线」面板按 digID 直接回放全过程）
func (s *Service) run(digID, accountID, mode, resume, jd, intent string, prior *priorInfo) {
	s.prog.begin(digID) // v3.11.0 FR-B：实时进度跟踪开始
	defer s.prog.end(digID)
	ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "deepdig", ID: digID}) // 每场成本归因
	var trRec *trace.Rec
	trRec, ctx = s.LLM.OpenTrace(ctx, "deepdig", accountID, digID) // 业务级开账（llm 层只续不收）
	ok := false
	digFail := func(msg string) { // 失败同时落动线（后台看得到失败原因与在哪一步）
		if trRec != nil {
			trRec.Fail(msg)
		}
		s.fail(digID, msg)
	}
	defer func() {
		if trRec != nil {
			trRec.Finish(ok, "")
		}
	}()
	if trRec != nil {
		sp := trRec.Begin("dig_entry", "深挖入口（run 两火执行）")
		sp.In(fmt.Sprintf("dig=%s mode=%s resume=%d 字 jd=%d 字 prior=%s", digID, mode, len(resume), len(jd), priorClassOf(prior)))
		sp.End()
	}
	// v3.11.0 FR-B：S11 主段（fingerprint→directions→gaps→draft 同一调用内按字符占比推进）
	s.prog.stage(digID, "fingerprint")
	ctx11, ctr11 := llm.WithCharsCounter(ctx)
	s.prog.setCounter(digID, ctr11)
	var f1 Fire1
	if err := s.LLM.CompleteJSON(ctx11, accountID, "S11", s11Vars(resume, intent, jd, prior), &f1); err != nil {
		digFail(err.Error())
		return
	}
	// v3.10.0 R12 无依据不入账：双基准分必须携带评分依据卡，三重校验不过拒收重生成。
	// 拒收后用修复二发链重试一次（带上校验错误明细）；仍不过则整单失败——裸分数不得入账。
	if verr := s.validateScoreCards(&f1, resume); verr != nil {
		if trRec != nil {
			sp := trRec.Begin("score_card_reject", "R12 评分依据卡校验拒收（重生成）")
			sp.Out(verr.Error())
			sp.End()
		}
		var f1b Fire1
		if err2 := s.LLM.RegenerateJSON(ctx11, accountID, "S11", s11Vars(resume, intent, jd, prior),
			&f1, verr.Error(), &f1b); err2 != nil { // v3.11.0：计数器 ctx 续用——重生成输出继续累计，进度不回退
			digFail("评分依据卡校验不过且重生成失败：" + verr.Error())
			return
		}
		f1 = f1b
		if verr2 := s.validateScoreCards(&f1, resume); verr2 != nil {
			digFail("评分依据卡二轮校验仍不过（拒收，不入账）：" + verr2.Error())
			return
		}
	}
	// 分数唯一权威来源 = 评分依据卡（R12 通过后同步 scores 口径，防双源不一致）
	if f1.ScoreCards.Resume != nil {
		f1.Scores.Resume = f1.ScoreCards.Resume.Total
	}
	if f1.ScoreCards.Ability != nil {
		f1.Scores.Ability = f1.ScoreCards.Ability.Total
	}
	// v3.11.0 FR-D：重投三档确定性强制（分数诚信硬闸——先于硬缺口对账：分数口径先钉死，叙事照常生成）
	if prior != nil {
		if note := enforcePrior(&f1, prior); note != "" && trRec != nil {
			sp := trRec.Begin("prior_enforce", "历史版本评分连续性强制（重投三档）")
			sp.Out(note)
			sp.End()
		}
	}
	// v3.10.2 确定性硬缺口对账（存在性与叙述拆开——见 hardgap.go）：
	//   ① 硬缺口清单 = benchmark gap/unwritten 态 − 简历文本命中（纯代码，零 LLM）
	//   ② LLM gap 卡未覆盖全部硬缺口 → R12 同款拒收重生成（带违规明细定向补写）
	//   ③ 重生成仍漏 / 重生成破坏 R12 → 确定性模板合成（锚点=最邻近句，零 LLM）
	// 产品保证：硬缺口清单非空时，用户界面必须呈现全部硬缺口（无论 LLM 返回什么）。
	hardMisses := s.reconcileHardGaps(ctx11, accountID, resume, intent, jd, &f1, prior, trRec) // v3.11.0：计数器 ctx + prior 透传（重生成进度不回退）
	for _, hg := range hardMisses {
		f1.Segments = append(f1.Segments, SynthesizeGapSegment(hg, resume))
	}
	if len(hardMisses) > 0 {
		if trRec != nil {
			sp := trRec.Begin("hard_gap_synth", "确定性模板合成 gap 体检卡（重生成后仍漏的硬缺口）")
			topics := make([]string, 0, len(hardMisses))
			for _, hg := range hardMisses {
				topics = append(topics, hg.Topic)
			}
			sp.Out(fmt.Sprintf("合成 %d 条：%s", len(hardMisses), strings.Join(topics, "、")))
			sp.End()
		}
		log.Printf("[deepdig] 硬缺口确定性合成 %d 条 gap 体检卡（dig=%s）", len(hardMisses), digID)
	}
	// v5.2 兼容：S11 v3 不再产出 resume_a/b；版本库不能为空——回填原文全文（结构解析后续由 s35 补）
	if strings.TrimSpace(f1.ResumeA.FullText) == "" {
		f1.ResumeA.FullText = resume
	}
	if strings.TrimSpace(f1.ResumeB.FullText) == "" {
		f1.ResumeB.FullText = resume
	}
	f1raw, _ := json.Marshal(f1)
	now := time.Now().UTC().Format(time.RFC3339)
	s.prog.stage(digID, "draft") // v3.11.0 FR-B：S11 完成（后处理+落库；进度=submit+S11 段）
	if _, err := s.DB.Exec(`UPDATE deep_digs SET fire1_json=?, state='fire1_done', updated_at=? WHERE id=?`, string(f1raw), now, digID); err != nil {
		digFail(err.Error())
		return
	}
	if trRec != nil {
		sp := trRec.Begin("fire1_persist", "Fire1 落库检查点（差距清单/方向卡/位置分/简历双版本）")
		sp.Out(fmt.Sprintf("差距 %d 条 · 方向 %d 个 · 分位 %.0f", len(f1.GapItems), len(f1.Directions), f1.Position.Percentile))
		sp.End()
	}
	// Fire1 产物落库：差距清单 + 方向卡 + 位置分 + 简历版本（整组一个事务）
	tx, err := s.DB.Begin()
	if err != nil {
		digFail(err.Error())
		return
	}
	defer tx.Rollback()
	for _, g := range f1.GapItems {
		gid, _ := newID("gap")
		if _, err := tx.Exec(`INSERT INTO gap_items(id,account_id,deep_dig_id,title,description,priority,confidence,status,created_at) VALUES(?,?,?,?,?,?,?, 'open', ?)`,
			gid, accountID, digID, g.Title, g.Desc, g.Priority, 50.0, now); err != nil {
			digFail(err.Error())
			return
		}
	}
	for i, d := range f1.Directions {
		did, _ := newID("dir")
		gapsJSON, _ := json.Marshal(d.Gaps)
		if _, err := tx.Exec(`INSERT INTO direction_cards(id,account_id,deep_dig_id,rank,title,why,pool_position,gaps_json,underrated,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			did, accountID, digID, i+1, d.Title, d.Why, d.PoolPosition, string(gapsJSON), d.Underrated, now); err != nil {
			digFail(err.Error())
			return
		}
	}
	// v3.10.0：体检卡落库（interact_segments，quote 逐字硬闸不过即丢弃该条——宁缺毋假）
	// + 主张池（claims：每条 safe/gap 段落挂能力五维归属，供面试抽样）
	s.persistSegments(tx, accountID, digID, f1, resume, now)
	weakDims := score.WeakestDims(f1.ScoreCards.Ability)
	s.persistClaims(tx, accountID, digID, f1, weakDims, now)
	if _, err := tx.Exec(`INSERT INTO position_scores(account_id,dig_id,resume_score,ability_score,percentile,pool_type,note,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		accountID, digID, f1.Scores.Resume, f1.Scores.Ability, f1.Position.Percentile, f1.Position.Pool, "deepdig", now); err != nil {
		digFail(err.Error())
		return
	}
	raJSON, _ := json.Marshal(f1.ResumeA)
	rbJSON, _ := json.Marshal(f1.ResumeB)
	for ver, payload := range map[string]string{"A": string(raJSON), "B": string(rbJSON)} {
		vid, _ := newID("rv")
		if _, err := tx.Exec(`INSERT INTO resume_versions(id,account_id,dig_id,ver,payload_json,created_at) VALUES(?,?,?,?,?,?)`,
			vid, accountID, digID, ver, payload, now); err != nil {
			digFail(err.Error())
			return
		}
	}
	if err := tx.Commit(); err != nil {
		digFail(err.Error())
		return
	}

	// v4.0 圆桌评审（§5.5）：S30 内嵌于 fire1 与 fire2 之间（权重 35%；失败走既有 fail()
	// 额度回补链路——附录 B.1；幂等：同 dig 重跑整组重建）。直播时钟 roundtable_started_at
	// 在此开启（director 时间轴相对此刻；客户端开场入座动画盖住 S11 生成空窗）。
	nowRT := time.Now().UTC().Format(time.RFC3339)
	if _, uerr := s.DB.Exec(`UPDATE deep_digs SET roundtable_started_at=?, updated_at=? WHERE id=?`, nowRT, nowRT, digID); uerr != nil {
		digFail(uerr.Error())
		return
	}
	s.prog.stage(digID, "roundtable")
	ctx30, ctr30 := llm.WithCharsCounter(ctx)
	s.prog.setCounter(digID, ctr30)
	fpJSON, _ := json.Marshal(f1.Fingerprint)
	scJSON, _ := json.Marshal(f1.ScoreCards)
	prJSON, _ := json.Marshal(f1.Segments)
	if len(f1.Seats) > 0 {
		// v5.2 S11 v3：五席已并入 S11，S30 退役——直接落圆桌意见/事件
		if err := s.persistS11Seats(digID, accountID, &f1); err != nil {
			digFail("S11 五席落库失败：" + err.Error())
			return
		}
	} else if rerr := s.Roundtable.RunS30(ctx30, accountID, digID, roundtable.S30Input{
		Resume: resume, JD: jd, Intent: intent,
		FingerprintJSON: string(fpJSON),
		ScoreCardsJSON:  string(scJSON),
		PriorJSON:       string(prJSON),
	}); rerr != nil {
		digFail("圆桌评议未成功：" + rerr.Error())
		return
	}
	s.prog.stage(digID, "roundtable_done")

	// Fire 2（jd 模式必跑；通用模式也跑市场校准轻量版）
	// v3.11.0 FR-B：S12 段进度（jd_resume=jd_decode / resume_only=scoring 市场校准）——新计数器从 0 起
	s12Stage := "scoring"
	if mode == "jd_resume" {
		s12Stage = "jd_decode"
	}
	s.prog.stage(digID, s12Stage)
	ctx12, ctr12 := llm.WithCharsCounter(ctx)
	s.prog.setCounter(digID, ctr12)
	var f2 Fire2
	if err := s.LLM.CompleteJSON(ctx12, accountID, "S12", map[string]string{
		"jd": jd, "fingerprint": strings.Join(f1.Fingerprint.Skills, "、"),
	}, &f2); err != nil {
		digFail(err.Error())
		return
	}
	f2raw, _ := json.Marshal(f2)
	// v5.0 段二编排（FR-50-21 / 04 §5）：段一装配 + S35 意见卡——先于 reported（进度段完整）；
	// 失败只落 stage2_status='failed'，深挖单照常完成（段一完整可用）。
	// report id 经 state 端点下发（deep_digs 不加列——只加不改清单外）。
	s.prog.stage(digID, "s35_cards")
	s.buildReviewStage(ctx, digID, accountID, resume, jd, &f1)
	if _, err := s.DB.Exec(`UPDATE deep_digs SET fire2_json=?, state='reported', updated_at=? WHERE id=?`, string(f2raw), now, digID); err != nil {
		digFail(err.Error())
		return
	}
	// v3.11.0 FR-D：版本库 original 行（原始输入 + 终分 + R12 双卡快照——重投判定与版本史的数据底座）
	s.writeOriginalHistory(accountID, digID, resume, &f1)
	ok = true
}

func (s *Service) fail(digID, msg string) {
	_, _ = s.DB.Exec(`UPDATE deep_digs SET state='failed', error=?, updated_at=? WHERE id=?`,
		msg, time.Now().UTC().Format(time.RFC3339), digID)
	// v3.14.1 FR-B3：失败回补免费额度——该单 dig_free ledger 行删除，free_digs_remaining 恢复
	//（失败不烧额度；付费单无 dig_free 行，DELETE 天然无操作；重复失败幂等）。
	_, _ = s.DB.Exec(`DELETE FROM ledger_entries WHERE kind='dig_free' AND ref_id=?`, digID)
}

/* ---------- 查询 ---------- */

// priorClassOf 归因日志用（nil → none）
// fingerprintReuseWithin v4.0 §5.7/D7：同指纹简历 d 内的已评单复用判定
// （hash = sha256 前 12 同源口径；复用单必须是已终态 reported——failed 单走 D1 重试链路）。
func (s *Service) fingerprintReuseWithin(accountID, resumeText string, d time.Duration) (string, string, bool) {
	sum := sha256.Sum256([]byte(resumeText))
	hash := hex.EncodeToString(sum[:12])
	cutoff := time.Now().UTC().Add(-d).Format(time.RFC3339)
	var id, createdAt string
	err := s.DB.QueryRow(`SELECT id, created_at FROM deep_digs WHERE account_id=? AND resume_hash=? AND state='reported' AND created_at > ?
                ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID, hash, cutoff).Scan(&id, &createdAt)
	if err == nil {
		return id, createdAt, true
	}
	return "", "", false
}

func priorClassOf(p *priorInfo) string {
	if p == nil {
		return "none"
	}
	return p.Class
}

// LatestState 最新深挖状态（断点续跑）。
// v3.11.0 PRD v1.5 FR-B/FR-C 增量（纯增量字段，旧客户端不受影响）：
//
//	stages[]/stage/stage_index/stages_total/stage_label/progress/chars_out/chars_expected/
//	elapsed_sec/error/inputs{}/free_digs_remaining/free_interviews_remaining
func (s *Service) LatestState(accountID string) (map[string]any, error) {
	var digID, mode, state, createdAt, errCol, resumeText, jdText, intent string
	err := s.DB.QueryRow(`SELECT id, mode, state, created_at, COALESCE(error,''), COALESCE(resume_text,''), COALESCE(jd_text,''), COALESCE(intent,'')
                FROM deep_digs WHERE account_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`,
		accountID).Scan(&digID, &mode, &state, &createdAt, &errCol, &resumeText, &jdText, &intent)
	if err == sql.ErrNoRows {
		// v4.0 附录 A「免费次数动态化」：无 dig 短回包也带 free_digs_remaining
		//（开播确认卡「本月免费名额 1/1」的服务端单源；付费用户不下发该口径的 UI 由客户端判 tier）
		return map[string]any{"has_dig": false, "free_digs_remaining": s.freeDigsRemaining(accountID)}, nil
	}
	if err != nil {
		return nil, derr("INTERNAL", err.Error())
	}
	out := map[string]any{
		"has_dig": true, "dig_id": digID, "mode": mode, "state": state, "created_at": createdAt,
		"phases": s.Cfg.Flow("deepdig_phases"),
	}
	// v3.11.0 FR-B：阶段列表（含首项 submit「读取简历」；jd 模式含 JD 三层解码）
	labels := s.stageLabels()
	keys := stageList(mode)
	stages := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		stages = append(stages, map[string]any{"key": k, "label": labels[k]})
	}
	out["stages"] = stages
	out["stages_total"] = len(keys)
	if t, e := time.Parse(time.RFC3339, createdAt); e == nil {
		out["elapsed_sec"] = int(time.Since(t).Seconds())
	}
	// v3.11.0 FR-C：本单输入回传（用户自己的数据——输入页预填/失败零重新粘贴）
	out["inputs"] = map[string]any{"mode": mode, "resume_text": resumeText, "jd_text": jdText, "intent": intent}
	// v5.0 FR-50-21：评审报告 id（客户端凭它拉 /api/review/report/{id}——编辑模块数据源单锚）
	out["review_report_id"] = (&store.Store{DB: s.DB}).LatestReviewReportID(accountID)

	switch state {
	case "reported":
		last := keys[len(keys)-1]
		out["progress"] = 100
		out["stage"] = last
		out["stage_index"] = len(keys)
		out["stage_label"] = labels[last]
	case "failed":
		out["error"] = errCol // v3.11.0 FR-C：失败原因透出（等待页失败卡）
		out["progress"] = 0
		out["stage"] = keys[len(keys)-1]
		out["stage_index"] = len(keys)
		out["stage_label"] = labels[keys[len(keys)-1]]
	default: // digging | fire1_done（v4.0：含 roundtable 内嵌窗——state 不新增，用 stages 表达）
		stage, chars, ok := s.prog.snapshot(digID)
		explicit := ""
		expected := s.charsExpected("S11")
		if ok && (stage == "scoring" || stage == "jd_decode") {
			explicit = stage // S12 运行中
			expected = s.charsExpected("S12")
		} else if ok && (stage == "roundtable" || stage == "roundtable_done") {
			explicit = stage // v4.0：S30 运行中/已落库（S12 未起）
			expected = s.charsExpected("S30")
		} else if state == "fire1_done" {
			explicit = "draft" // S11 已落库（S12 未起或孤儿单）
		} else if ok && stage == "draft" {
			explicit = "draft"
		}
		prog, st, idx := progressCalc(s.Cfg.Server().DeepDig.ProgressWeights, mode, explicit, int(chars), expected)
		out["progress"] = prog
		out["stage"] = st
		out["stage_index"] = idx
		out["stage_label"] = labels[st]
		out["chars_out"] = int(chars)
		out["chars_expected"] = expected
	}
	// v4.0 圆桌状态块（§5.4：roundtable:{started_at, finished, cursor_max}；
	// finished ⇔ state=reported——不是「S30 完成」也不是「verdict 播完」）
	var rtStarted, s30Raw string
	_ = s.DB.QueryRow(`SELECT COALESCE(roundtable_started_at,''), COALESCE(s30_json,'') FROM deep_digs WHERE id=?`, digID).Scan(&rtStarted, &s30Raw)
	var rtCursorMax int
	_ = s.DB.QueryRow(`SELECT COALESCE(MAX(seq),0) FROM roundtable_events WHERE dig_id=?`, digID).Scan(&rtCursorMax)
	out["roundtable"] = map[string]any{
		"started_at": rtStarted, "finished": state == "reported", "cursor_max": rtCursorMax,
		"s30_done": s30Raw != "",
	}
	// v3.11.0 FR-E：免费额度单源下发（iOS 首页按钮副文案/门禁弹窗口径——付费用户 iOS 侧不展示）
	out["free_digs_remaining"] = s.freeDigsRemaining(accountID)
	out["free_interviews_remaining"] = s.freeInterviewsRemaining(accountID)
	return out, nil
}

// freeDigsRemaining 本月剩余免费深挖次数（免额度口径单源；付费用户 iOS 侧不展示）
func (s *Service) freeDigsRemaining(accountID string) int {
	dd := s.Cfg.Server().DeepDig
	monthStart := time.Now().UTC().Format("2006-01") + "-01T00:00:00Z"
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM ledger_entries WHERE account_id=? AND kind='dig_free' AND created_at >= ?`,
		accountID, monthStart).Scan(&n)
	r := dd.FreeMonthly - n
	if r < 0 {
		r = 0
	}
	return r
}

// freeInterviewsRemaining 今日剩余免费面试场次（服务端 Interview.FreeDaily 单源）
func (s *Service) freeInterviewsRemaining(accountID string) int {
	cap := s.Cfg.Server().Interview.FreeDaily
	if cap <= 0 {
		cap = 3
	}
	dayStart := time.Now().UTC().Format("2006-01-02") + "T00:00:00Z"
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM interview_sessions WHERE account_id=? AND created_at >= ?`,
		accountID, dayStart).Scan(&n)
	r := cap - n
	if r < 0 {
		r = 0
	}
	return r
}

// WaitReport 轮询辅助：state 达到终态（reported/failed）或超时
func (s *Service) WaitReport(accountID string, timeout time.Duration) string {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var state string
		_ = s.DB.QueryRow(`SELECT state FROM deep_digs WHERE account_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).Scan(&state)
		if state == "reported" || state == "failed" {
			return state
		}
		time.Sleep(50 * time.Millisecond)
	}
	return "timeout"
}

/* ---------- 报告（付费墙门控核心） ---------- */

// 报告视图：条目级门控——免费层每节前 2 条可见，其余 locked（数据不出服务端）
type reportView struct {
	Mode   string         `json:"mode"`
	State  string         `json:"state"`
	Tier   string         `json:"tier"`
	Scores map[string]any `json:"scores"`
	// v3.13.0 FR-A：平滑展示出口（raw 字段不动；旧客户端忽略新字段）
	ScoresDisplay       map[string]any   `json:"scores_display,omitempty"`
	Position            map[string]any   `json:"position"`
	Directions          []map[string]any `json:"directions"`
	Underrated          []string         `json:"underrated_things"`
	Gaps                []map[string]any `json:"gap_items"` // 差距清单全员可见（驱动每日引擎）
	ResumeA             versionView      `json:"resume_a"`
	ResumeB             versionView      `json:"resume_b"`
	VersionCompare      []any            `json:"version_compare"` // 营销对照：全员可见
	FirstBatchQuestions []string         `json:"first_batch_questions"`
	JD                  *jdView          `json:"jd_decode,omitempty"`
	ExportA             bool             `json:"export_a_allowed"`
	ExportB             bool             `json:"export_b_allowed"`
}

type versionView struct {
	Locked     bool          `json:"locked"` // 整版锁定（B 版对 free/basic）
	UnlockNote string        `json:"unlock_note,omitempty"`
	Sections   []sectionView `json:"sections"`
	FullText   string        `json:"full_text,omitempty"` // 仅解锁层可见
	VersionID  string        `json:"version_id"`
}

type sectionView struct {
	Title string     `json:"title"`
	Items []itemView `json:"items"`
}

type itemView struct {
	Text   string `json:"text,omitempty"`
	Locked bool   `json:"locked"`
}

type jdView struct {
	Surface     []string         `json:"surface"`
	Real        []map[string]any `json:"real"`
	Latent      []string         `json:"latent"`
	ItemGrades  []map[string]any `json:"item_grades"`
	PainCard    map[string]any   `json:"pain_card"`
	Coverage    []map[string]any `json:"coverage_map"`
	Predictions []map[string]any `json:"prediction_list"`
	MarketCal   map[string]any   `json:"market_calibration"`
}

// Report 生成门控报告
// v3.14.1 F3（自主研判带走）：选取只认 state='reported'——旧版「最新单不论 state」让一次 failed
// 毒化全部下游（体检 / 1+1 生成 / 查看 / 导出 / 按需全灭）；改为最新 reported 单优先，
// failed 单不遮挡历史报告（其失败态由 /api/deepdig/state 端点表达，D1 重试动线接管）。
func (s *Service) Report(accountID, tier string) (map[string]any, error) {
	var digID, mode, state, fire1Raw, fire2Raw, resumeRaw string
	err := s.DB.QueryRow(`SELECT id, mode, state, fire1_json, COALESCE(fire2_json,''), COALESCE(resume_text,'') FROM deep_digs
                WHERE account_id=? AND state='reported' ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).
		Scan(&digID, &mode, &state, &fire1Raw, &fire2Raw, &resumeRaw)
	if err == sql.ErrNoRows {
		return nil, derr("NOT_FOUND", "还没有完成的深挖报告，先完成一次深挖")
	}
	if err != nil {
		return nil, derr("INTERNAL", err.Error())
	}
	if state != "reported" {
		return nil, derr("BAD_REQUEST", "深挖尚未完成（state="+state+"），稍后再试")
	}
	var f1 Fire1
	if err := json.Unmarshal([]byte(fire1Raw), &f1); err != nil {
		return nil, derr("INTERNAL", "深挖产物解析失败")
	}

	v := &reportView{
		Mode: mode, State: state, Tier: tier,
		Scores:              map[string]any{"resume": f1.Scores.Resume, "ability": f1.Scores.Ability},
		Position:            map[string]any{"percentile": f1.Position.Percentile, "wording": f1.Position.Wording, "pool": f1.Position.Pool},
		Underrated:          f1.UnderratedThings,
		VersionCompare:      toAnySlice(f1.VersionCompare),
		FirstBatchQuestions: f1.FirstBatchQuestions,
	}
	// v3.13.0 FR-A 出分口 ①：三分数平滑展示（n=R12 卡五维=5；分数本体取整由客户端按口径格式化）。
	// raw 字段原样保留（DB/旧客户端兼容）；_display 增量字段供新客户端与 QA 对账（A8-2）。
	sm := s.Cfg.ScoreSmoothing()
	v.ScoresDisplay = map[string]any{
		"resume":  score.Round1(score.Smooth(f1.Scores.Resume, 5, sm)),
		"ability": score.Round1(score.Smooth(f1.Scores.Ability, 5, sm)),
	}
	for _, d := range f1.Directions {
		dm := map[string]any{
			"title": d.Title, "why": d.Why, "pool_position": d.PoolPosition, "gaps": d.Gaps, "underrated": d.Underrated,
		}
		// v3.6 钱途与证据资产透传（旧版 S3_R1 资产；字段缺省时不加——旧报告兼容）
		if d.DimensionScores != nil {
			dm["dimension_scores"] = d.DimensionScores
			// v3.13.0 FR-A 出分口 ①：各方向匹配分（五维均分）平滑展示——n=5（方向证据维度数）。
			// 逐维子分保持 raw（证据本身，不进平滑——A4 明示）；均分为估计量，平滑。
			dm["dimension_avg_display"] = score.Round1(score.Smooth(d.DimensionScores.Average(), 5, sm))
		}
		if len(d.Evidence) > 0 {
			ev := make([]map[string]any, 0, len(d.Evidence))
			for _, e := range d.Evidence {
				// 证据硬闸：quote 必须是简历原文的逐字子串，找不到则丢弃（宁缺毋假——产品信誉的根基）
				if e.Quote != "" && strings.Contains(resumeRaw, e.Quote) {
					ev = append(ev, map[string]any{"quote": e.Quote, "source": e.Source, "supports": e.Supports})
				}
			}
			dm["evidence"] = ev
		}
		if d.SalaryEstimate != nil {
			dm["salary_estimate"] = d.SalaryEstimate
		}
		if len(d.ExpectedScoreRange) == 2 {
			dm["expected_score_range"] = d.ExpectedScoreRange
		}

		// v3.8 投递搜索词透传（旧报告无此字段时不加——iOS 端本地兜底）
		if len(d.JobKeywords) > 0 {
			dm["job_keywords"] = d.JobKeywords
		}
		v.Directions = append(v.Directions, dm)
	}

	// 差距清单（全员可见——每日引擎的燃料）
	rows, qerr := s.DB.Query(`SELECT id, title, description, priority, confidence, status FROM gap_items
                WHERE account_id=? AND deep_dig_id=? ORDER BY rowid`, accountID, digID)
	if qerr != nil {
		return nil, derr("INTERNAL", qerr.Error())
	}
	defer rows.Close()
	for rows.Next() {
		var gid, title, desc, prio, status string
		var conf float64
		_ = rows.Scan(&gid, &title, &desc, &prio, &conf, &status)
		v.Gaps = append(v.Gaps, map[string]any{
			"id": gid, "title": title, "desc": desc, "priority": prio, "confidence": conf, "status": status,
		})
	}
	// v3.6 对账纪律：confidence_gain 的来源说明（LLM 产物存 fire1_json；行序与入库序一致时按序回填）
	for i := range v.Gaps {
		if i < len(f1.GapItems) && f1.GapItems[i].Reconciliation != "" {
			v.Gaps[i]["reconciliation"] = f1.GapItems[i].Reconciliation
		}
	}
	// v3.11.0 PRD v1.5 FR-A：全局钱途档（salary_band）全线下线——此处停止填充且字段已删。
	// 旧报告行里的历史 JSON 不受影响（该字段是组装时注入的）；iOS SalaryBand 解码结构保留兼容旧缓存。
	// 钱途叙事唯一保留：方向级 salary_estimate（方向卡徽标 / 方向详情 / 资产库「薪资对比」）。

	// 简历版本门控（v11 单档定价）：free → 两版各节前 2 条预览；非 free（订阅）→ A/B 全量同时交付
	var vaID, vbID, vaRaw, vbRaw string
	_ = s.DB.QueryRow(`SELECT id, payload_json FROM resume_versions WHERE dig_id=? AND ver='A'`, digID).Scan(&vaID, &vaRaw)
	_ = s.DB.QueryRow(`SELECT id, payload_json FROM resume_versions WHERE dig_id=? AND ver='B'`, digID).Scan(&vbID, &vbRaw)
	var docA, docB ResumeDoc
	_ = json.Unmarshal([]byte(vaRaw), &docA)
	_ = json.Unmarshal([]byte(vbRaw), &docB)

	freePreview := 2
	paid := tier != "free"
	v.ResumeA = gateVersion(docA, vaID, !paid, freePreview, false)
	v.ResumeB = gateVersion(docB, vbID, !paid, freePreview, !paid)
	v.ResumeB.UnlockNote = docB.UnlockNote
	v.ExportA = paid
	v.ExportB = paid

	// JD 解码（jd 模式；全员可见——认知渗透点）
	if mode == "jd_resume" && fire2Raw != "" {
		var f2 Fire2
		if json.Unmarshal([]byte(fire2Raw), &f2) == nil {
			jv := &jdView{
				Surface: f2.JDDecode.Surface,
				Latent:  f2.JDDecode.Latent,
			}
			for _, r := range f2.JDDecode.Real {
				jv.Real = append(jv.Real, map[string]any{"jd_says": r.JDSays, "actually_wants": r.ActuallyWants, "why": r.Why})
			}
			for _, g := range f2.ItemGrades {
				jv.ItemGrades = append(jv.ItemGrades, map[string]any{"item": g.Item, "grade": g.Grade, "note": g.Note})
			}
			jv.PainCard = map[string]any{"why_hiring": f2.PainCard.WhyHiring, "team_context": f2.PainCard.TeamContext}
			for _, c := range f2.CoverageMap {
				jv.Coverage = append(jv.Coverage, map[string]any{"area": c.Area, "status": c.Status, "detail": c.Detail})
			}
			for _, p := range f2.PredictionList {
				jv.Predictions = append(jv.Predictions, map[string]any{"question": p.Question, "probability": p.Probability, "struck": p.Struck})
			}
			jv.MarketCal = map[string]any{"pool": f2.MarketCalibration.Pool, "vs_pool": toAnySlice(f2.MarketCalibration.VsPool)}
			v.JD = jv
		}
	}
	out, _ := json.Marshal(v)
	var m map[string]any
	_ = json.Unmarshal(out, &m)
	// v3.9.12 App 契约对齐（iOS DigReport 解码失败修复——曾致开挖成功后报告页空白）：
	//   ① dig_id/phases 平铺字段；② resume_versions 嵌套 {a,b}（旧平铺 resume_a/resume_b 保留）；
	//   ③ 版本条目 id（=version_id）、节 heading（=title）——App 端字段名逐一对齐。
	m["dig_id"] = digID
	m["phases"] = s.Cfg.Flow("deepdig_phases")
	m["resume_versions"] = map[string]any{"a": compatVersion(v.ResumeA), "b": compatVersion(v.ResumeB)}
	// v3.10.0 PRD v1.4：score_cards（评分依据卡）+ interact（交互确认层）。
	// 旧报告（S11 ≤v3 无这些产物）返回 nil 字段——iOS 判空降级（P2/P3 不渲染，不砸不崩）。
	if sc := s.ScoreCardsView(accountID, digID); sc != nil {
		m["score_cards"] = sc
	}
	if iv, ierr := s.InteractView(accountID, digID); ierr == nil {
		if segs, ok := iv["segments"].([]map[string]any); !ok || len(segs) > 0 {
			m["interact"] = iv
		}
	}
	return m, nil
}

// compatVersion App 契约版本视图（DigStartBox/ResumeVersions 解码对齐）：id/locked/unlock_note/
// full_text/sections[{heading,items[{text,locked}]}]——服务端 versionView 的同构改名。
func compatVersion(v versionView) map[string]any {
	secs := make([]map[string]any, 0, len(v.Sections))
	for _, sec := range v.Sections {
		items := make([]map[string]any, 0, len(sec.Items))
		for _, it := range sec.Items {
			items = append(items, map[string]any{"text": it.Text, "locked": it.Locked})
		}
		secs = append(secs, map[string]any{"heading": sec.Title, "items": items})
	}
	out := map[string]any{"id": v.VersionID, "locked": v.Locked, "sections": secs}
	if v.UnlockNote != "" {
		out["unlock_note"] = v.UnlockNote
	}
	if v.FullText != "" {
		out["full_text"] = v.FullText
	}
	return out
}

// gateVersion 版本门控：lockedWhole=整版锁（只给前2条预览）；sectionLock=每节前 N 条
func gateVersion(doc ResumeDoc, versionID string, sectionLock bool, previewN int, lockedWhole bool) versionView {
	v := versionView{VersionID: versionID, Locked: lockedWhole, Sections: []sectionView{}}
	for _, sec := range doc.Sections {
		sv := sectionView{Title: sec.Title, Items: []itemView{}}
		for i, item := range sec.Items {
			if (sectionLock || lockedWhole) && i >= previewN {
				sv.Items = append(sv.Items, itemView{Locked: true})
				continue
			}
			sv.Items = append(sv.Items, itemView{Text: item})
		}
		v.Sections = append(v.Sections, sv)
	}
	if !sectionLock && !lockedWhole {
		v.FullText = doc.FullText
	}
	return v
}

/* ---------- 导出 ---------- */

// ExportLatest 按版本字母导出（v3.8：iOS 导出按钮的便捷端点——解析用户最新深挖的 A/B 版本）。
// 与 ExportText 同一门控（A/B 均为订阅权益），只是省去客户端先查 version_id 的往返。
// ExportLatest 导出（v3.14.0 FR-B B5-1 改版）：输出最新 1+1 产物——
// ver ∈ {"1","A"}→简历 1 · 现方向增强版；{"2","B"}→简历 2 · 转向定制版；缺省=1。
// 数据源 = 该账号最新深挖的 oneplus1/ondemand done 任务 result_json（旧 A/B 表退役不可达）。
// 门控：free → ENTITLEMENT_MISSING（导出为订阅权益，与既有 A/B 门控口径一致）。
func (s *Service) ExportLatest(accountID, ver, tier string) (string, string, error) {
	which := "1"
	switch ver {
	case "1", "A", "":
		which = "1"
	case "2", "B":
		which = "2"
	default:
		return "", "", derr("BAD_REQUEST", "version 必须为 1 或 2（1=现方向增强版，2=转向定制版）")
	}
	if tier == "free" {
		return "", "", derr("ENTITLEMENT_MISSING", "1+1 简历导出属于 Pro 订阅权益（¥29.7/季，两版同交付）")
	}
	digID, err := s.latestDigID(accountID)
	if err != nil {
		return "", "", err
	}
	var resultRaw string
	qerr := s.DB.QueryRow(`SELECT COALESCE(result_json,'') FROM resume_jobs
                        WHERE account_id=? AND dig_id=? AND kind IN ('oneplus1','ondemand') AND state='done'
                        ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID, digID).Scan(&resultRaw)
	if qerr == sql.ErrNoRows || resultRaw == "" {
		return "", "", derr("NOT_FOUND", "还没有 1+1 产物——先在深挖结果页生成（逐条体检确认越多质量越高）")
	}
	if qerr != nil {
		return "", "", derr("INTERNAL", qerr.Error())
	}
	var res OnePlus1Result
	if jerr := json.Unmarshal([]byte(resultRaw), &res); jerr != nil {
		return "", "", derr("INTERNAL", "产物解析失败")
	}
	doc := res.Resume1
	name := "简历 1 · 现方向增强版"
	if which == "2" {
		doc = res.Resume2
		name = "简历 2 · 转向定制版"
	}
	var b strings.Builder
	b.WriteString("PivotPath 简历 · " + name + "\n")
	b.WriteString("导出时间 " + time.Now().Format("2006-01-02 15:04") + "\n")
	b.WriteString(strings.Repeat("=", 40) + "\n\n")
	for _, sec := range doc.Sections {
		b.WriteString("## " + sec.Title + "\n")
		for _, item := range sec.Items {
			b.WriteString("· " + item + "\n")
		}
		b.WriteString("\n")
	}
	if doc.FullText != "" {
		b.WriteString(doc.FullText + "\n")
	}
	return which, b.String(), nil
}

// LatestPrimaryKeywords 最新深挖首选方向的投递搜索词（v3.8：导出响应携带——导出→去投递一站式；
// 无深挖/旧报告无该字段时返回 nil，客户端本地兜底）。
func (s *Service) LatestPrimaryKeywords(accountID string) []string {
	var fire1Raw string
	err := s.DB.QueryRow(`SELECT fire1_json FROM deep_digs WHERE account_id=? AND state='reported'
                ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).Scan(&fire1Raw)
	if err != nil || fire1Raw == "" {
		return nil
	}
	var f1 Fire1
	if json.Unmarshal([]byte(fire1Raw), &f1) != nil || len(f1.Directions) == 0 {
		return nil
	}
	return f1.Directions[0].JobKeywords
}

// ExportText 版本导出（纯文本；门控：A 需 basic+，B 需 pro）
func (s *Service) ExportText(accountID, versionID, tier string) (string, string, error) {
	var digID, ver, payload string
	err := s.DB.QueryRow(`SELECT dig_id, ver, payload_json FROM resume_versions WHERE id=? AND account_id=?`, versionID, accountID).
		Scan(&digID, &ver, &payload)
	if err == sql.ErrNoRows {
		return "", "", derr("NOT_FOUND", "简历版本不存在")
	}
	if err != nil {
		return "", "", derr("INTERNAL", err.Error())
	}
	if ver == "A" && tier == "free" {
		return "", "", derr("ENTITLEMENT_MISSING", "版本A完整版与导出属于 Pro 订阅权益（¥29.7/季，两版同交付）")
	}
	if ver == "B" && tier == "free" {
		return "", "", derr("ENTITLEMENT_MISSING", "版本B（高级版）属于 Pro 订阅权益（¥29.7/季，两版同交付）")
	}
	var doc ResumeDoc
	if err := json.Unmarshal([]byte(payload), &doc); err != nil {
		return "", "", derr("INTERNAL", "版本数据解析失败")
	}
	var b strings.Builder
	b.WriteString("PivotPath 简历 · 版本 " + ver + "\n")
	b.WriteString("导出时间 " + time.Now().Format("2006-01-02 15:04") + "\n")
	b.WriteString(strings.Repeat("=", 40) + "\n\n")
	for _, sec := range doc.Sections {
		b.WriteString("## " + sec.Title + "\n")
		for _, item := range sec.Items {
			b.WriteString("· " + item + "\n")
		}
		b.WriteString("\n")
	}
	if doc.FullText != "" {
		b.WriteString(doc.FullText + "\n")
	}
	return ver, b.String(), nil
}

/* ---------- 内部 ---------- */

func (s *Service) freeUsedThisMonth(tx *sql.Tx, accountID string) (int, error) {
	monthStart := time.Now().UTC().Format("2006-01") + "-01T00:00:00Z"
	var n int
	err := tx.QueryRow(`SELECT COUNT(*) FROM ledger_entries WHERE account_id=? AND kind='dig_free' AND created_at >= ?`,
		accountID, monthStart).Scan(&n)
	return n, err
}

func toAnySlice[T any](in []T) []any {
	out := make([]any, 0, len(in))
	for _, v := range in {
		out = append(out, v)
	}
	return out
}

func newID(prefix string) (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(b), nil
}

// persistS11Seats v5.2：S11 v3 的 seats 落成圆桌意见 + 直播事件，替代 S30。
func (s *Service) persistS11Seats(digID, accountID string, f1 *Fire1) error {
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, _ = tx.Exec(`DELETE FROM roundtable_opinions WHERE dig_id=?`, digID)
	_, _ = tx.Exec(`DELETE FROM roundtable_events WHERE dig_id=?`, digID)
	seq, evSeq := 0, 0
	headline := f1.VerdictLine.Reason
	if headline == "" {
		headline = "五席已完成评议"
	}
	for _, seat := range f1.Seats {
		for _, pt := range seat.Points {
			seq++
			oid := fmt.Sprintf("rop_%s_%d", digID[len(digID)-6:], seq)
			typ := "pro"
			if pt.Kind == "weakness" {
				typ = "con"
			}
			content := pt.Text
			if content == "" {
				content = seat.Verdict
			}
			if _, err := tx.Exec(`INSERT INTO roundtable_opinions(id,dig_id,account_id,seq,role,type,dimension,content,evidence_quote,resume_line_ref,industry_band,impact,template_json,weight,status,created_at)
				VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,0,'pending',?)`,
				oid, digID, accountID, seq, seat.Seat, typ, seat.Seat, content, pt.Anchor, pt.Anchor, "", seat.Verdict, "", now); err != nil {
				return err
			}
			evSeq++
			payload, _ := json.Marshal(map[string]any{"seq": evSeq, "t_ms": evSeq * 3500, "kind": "reveal", "role": seat.Seat,
				"opinion_id": oid, "content": content, "dimension": seat.Seat, "impact": seat.Verdict})
			_, _ = tx.Exec(`INSERT INTO roundtable_events(dig_id,seq,kind,role,opinion_id,payload_json,created_at) VALUES(?,?,?,?,?,?,?)`,
				digID, evSeq, "reveal", seat.Seat, oid, string(payload), now)
		}
	}
	evSeq++
	payload, _ := json.Marshal(map[string]any{"seq": evSeq, "t_ms": evSeq * 3500, "kind": "verdict", "headline": headline, "closing": f1.VerdictLine.Reason})
	_, _ = tx.Exec(`INSERT INTO roundtable_events(dig_id,seq,kind,role,opinion_id,payload_json,created_at) VALUES(?,?,?,?,?,?,?)`,
		digID, evSeq, "verdict", "", "", string(payload), now)
	if _, err := tx.Exec(`UPDATE deep_digs SET s30_json=? WHERE id=?`, `{"seats":true}`, digID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	log.Printf("[deepdig] S11 seats 落库：%d 意见 / %d 事件（S30 退役）", seq, evSeq)
	return nil
}
