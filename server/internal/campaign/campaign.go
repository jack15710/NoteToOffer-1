// Package campaign 作战包域（M5）：JD 深挖产出 → 作战交付物。
// 内容（v10 定价全量）：调研卡×4 / 面试官画像 / 14 天备战日历 / 谈判要点 / 反问 12 问 / JD 解码档案。
// 权益：campaign 买断（$49→$29）或 pro 季订阅；basic/free → ENTITLEMENT_MISSING。
package campaign

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"pivotpath/server/internal/jsonflex"
)

/* ---------- 错误 ---------- */

type cErr struct{ Code, Msg string }

func (e *cErr) Error() string    { return e.Code + ": " + e.Msg }
func err(code, msg string) error { return &cErr{Code: code, Msg: msg} }

// AsErr 提取业务错误码
func AsErr(e error) (code, msg string, ok bool) {
	if ce, is := e.(*cErr); is {
		return ce.Code, ce.Msg, true
	}
	return "", "", false
}

/* ---------- Service ---------- */

type Service struct {
	DB *sql.DB
}

// New 构造
func New(db *sql.DB) *Service { return &Service{DB: db} }

// jdDecodeItem / itemGrade 等中间结构——直接内联在 Get 里（单端点域，避免过度抽象）
type jdRealItem struct {
	JDSays        string `json:"jd_says"`
	ActuallyWants string `json:"actually_wants"`
	Why           string `json:"why"`
}

type itemGrade struct {
	Item  string `json:"item"`
	Grade string `json:"grade"`
	Note  string `json:"note"`
}

type coverageItem struct {
	Area   string `json:"area"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

type predictionItem struct {
	Question    string `json:"question"`
	Probability string `json:"probability"`
	Struck      bool   `json:"struck"`
}

type vsPoolItem struct {
	Dim       string `json:"dim"`
	You       string `json:"you"`
	PoolTop25 string `json:"pool_top25"`
}

/* ---------- 作战包 ---------- */

// Get 作战包全量（按权益门控；素材来自最近一次 JD 模式深挖，无 JD 深挖回退最近深挖）
func (s *Service) Get(accountID, tier string) (map[string]any, error) {
	if tier != "pro" && !s.hasCampaign(accountID) {
		return nil, err("ENTITLEMENT_MISSING", "作战包属于独立买断（$49→$29 上线价）或高级版权益")
	}

	// 最近 JD 模式深挖优先；没有则任意最近深挖（通用模式作战素材走市场校准线）
	var fire2Raw string
	err0 := s.DB.QueryRow(`SELECT fire2_json FROM deep_digs
		WHERE account_id=? AND state='reported' AND mode='jd_resume' AND fire2_json != ''
		ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).Scan(&fire2Raw)
	if err0 != nil {
		_ = s.DB.QueryRow(`SELECT fire2_json FROM deep_digs
			WHERE account_id=? AND state='reported' AND fire2_json != ''
			ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).Scan(&fire2Raw)
	}
	if fire2Raw == "" {
		return nil, err("NOT_FOUND", "先完成一次深挖（JD 模式产出最全），作战包才能组装")
	}

	var f2 struct {
		JDDecode struct {
			Surface []string     `json:"surface"`
			Real    []jdRealItem `json:"real"`
			Latent  []string     `json:"latent"`
		} `json:"jd_decode"`
		ItemGrades []itemGrade `json:"item_grades"`
		PainCard   struct {
			WhyHiring   string `json:"why_hiring"`
			TeamContext string `json:"team_context"`
		} `json:"pain_card"`
		CoverageMap       []coverageItem   `json:"coverage_map"`
		PredictionList    []predictionItem `json:"prediction_list"`
		MarketCalibration struct {
			Pool   string       `json:"pool"`
			VsPool []vsPoolItem `json:"vs_pool"`
		} `json:"market_calibration"`
		CampaignMaterial struct {
			InterviewerProfile string           `json:"interviewer_profile"`
			Calendar14d        jsonflex.Strings `json:"calendar_14d"`
			Negotiation        string           `json:"negotiation"`
			CounterAsks        jsonflex.Strings `json:"counter_asks"`
		} `json:"campaign_material"`
	}
	if json.Unmarshal([]byte(fire2Raw), &f2) != nil {
		return nil, err("INTERNAL", "作战素材损坏")
	}
	cm := f2.CampaignMaterial
	// v9.15：真实模型偶发把 counter_asks 返回空数组（v9.14 实测）——作战包「反问 12 问」不能空着。
	// 只做「确定性兜底」：优先用深挖已产出的 JD/pain/押题事实，缺字段时用通用问题，绝不编造公司事实。
	asks := cm.CounterAsks.Slice()
	if len(asks) == 0 {
		asks = counterAsksFallback(f2.PainCard.WhyHiring, f2.PainCard.TeamContext, f2.JDDecode.Real,
			f2.ItemGrades, f2.MarketCalibration.Pool, f2.PredictionList)
	}

	// 调研卡×4（确定性组装：全部锚定深挖产出）
	cards := []map[string]any{
		{
			"id": "rc_company", "title": "公司与岗位",
			"why_hiring":     firstNonEmpty(f2.PainCard.WhyHiring, "从 JD 与市场信号反推：岗位处于补强期"),
			"jd_says":        head(f2.JDDecode.Surface, 3),
			"actually_wants": headReal(f2.JDDecode.Real, 3),
			"how_to_use":     "开场 5 分钟内找到机会复述「你们要的其实是 X」——一面杀手锏",
		},
		{
			"id": "rc_team", "title": "团队与协作",
			"context":    firstNonEmpty(f2.PainCard.TeamContext, "团队画像待面中确认——准备 2 个探测性问题"),
			"probe_asks": head(asks, 3),
			"how_to_use": "反问环节按顺序抛出，观察对方回答的详略判断话语权结构",
		},
		{
			"id": "rc_exam", "title": "考点与押题",
			"high_probs": filterQ(f2.PredictionList, "high", 5),
			"red_areas":  redAreas(f2.CoverageMap),
			"struck":     struckCount(f2.PredictionList),
			"how_to_use": "大概率题逐题写 3 分钟口述稿；红区补 2 个摸题专项",
		},
		{
			"id": "rc_negotiation", "title": "谈判与定位",
			"pool":       firstNonEmpty(f2.MarketCalibration.Pool, "通用候选池"),
			"vs_pool":    f2.MarketCalibration.VsPool,
			"anchor":     firstNonEmpty(cm.Negotiation, "锚点策略：以候选池 P75 为锚，量化成果支撑上沿；先让对方出价"),
			"how_to_use": "报数字前先复述自己最强的量化战绩；对方压价时用 vs_pool 差异项顶住",
		},
	}

	// JD 解码档案（原样归档）
	archive := map[string]any{
		"jd_decode":       f2.JDDecode,
		"item_grades":     f2.ItemGrades,
		"coverage_map":    f2.CoverageMap,
		"prediction_list": f2.PredictionList,
	}

	return map[string]any{
		"generated_at":        time.Now().UTC().Format(time.RFC3339),
		"research_cards":      cards,
		"interviewer_profile": cm.InterviewerProfile,
		"calendar_14d":        cm.Calendar14d.Slice(),
		"negotiation":         cm.Negotiation,
		"counter_asks":        asks,
		"jd_archive":          archive,
	}, nil
}

// counterAsksFallback 反问 12 问的确定性兜底（v9.15）。
// 纪律：只使用已产出的 JD 原文/痛点卡/押题/候选池事实；字段缺失时用「不假设答案」的通用问题，
// 不编造公司内部数字。三轮各 4 问，与真实 counter_asks 的「按轮次分组」口径对齐。
func counterAsksFallback(whyHiring, teamContext string, real []jdRealItem, grades []itemGrade,
	pool string, predictions []predictionItem) []string {
	asks := []string{
		"团队今年最想优先解决的一个业务问题是什么？",
		"这个岗位是新增还是补招？背后的触发原因是什么？",
		"团队现在的分工和协作节奏是怎样的（周会/评审/跨团队对齐）？",
		"入职后 90 天，你们最希望看到什么结果？",
	}
	// 第二排：JD 真实诉求（锚定 JD 原文，优先 high/红区条目）
	if len(real) > 0 {
		asks = append(asks, "JD 里写「"+truncateRunes(real[0].JDSays, 24)+"」，实际工作中最典型的场景是什么？")
	} else {
		asks = append(asks, "这个岗位日常最典型的交付物是什么？")
	}
	if len(real) > 1 {
		asks = append(asks, "你们更看重的是「"+truncateRunes(real[1].ActuallyWants, 28)+"」这类经验吗？能举一个例子吗？")
	} else if len(predictions) > 0 {
		asks = append(asks, "面试会重点验证「"+truncateRunes(predictions[0].Question, 24)+"」这类问题吗？")
	} else {
		asks = append(asks, "这个岗位最重要的能力项是哪两项？")
	}
	if g := firstGrade(grades, "red"); g != "" {
		asks = append(asks, "在「"+truncateRunes(g, 20)+"」上，团队目前的基线是什么？")
	} else if g := firstGrade(grades, "gray"); g != "" {
		asks = append(asks, "「"+truncateRunes(g, 20)+"」在团队里通常是做到什么程度？")
	} else {
		asks = append(asks, "入职前如果只能补一项能力，你建议补哪项？")
	}
	if len(predictions) > 0 {
		asks = append(asks, "面试流程大概几轮？各轮分别侧重什么？")
	} else {
		asks = append(asks, "面试流程和决策链大概是什么样的？")
	}
	// 第三排：团队/成长/候选池（不假设答案）
	asks = append(asks,
		"这个岗位和上下游团队（产品/数据/运维）怎么配合？",
		firstNonEmpty(pool, "同岗位候选池")+" 里，你们最希望补强的是哪块能力？",
		"团队里做得好的同学，通常是什么路径成长起来的？",
		"如果入职，前三个月我会和谁配合最多？",
	)
	// 去重 + 截断到 12
	seen := map[string]bool{}
	out := make([]string, 0, 12)
	for _, a := range asks {
		a = strings.TrimSpace(a)
		if a == "" || seen[a] {
			continue
		}
		seen[a] = true
		out = append(out, a)
		if len(out) == 12 {
			break
		}
	}
	return out
}

func firstGrade(grades []itemGrade, grade string) string {
	for _, g := range grades {
		if g.Grade == grade && strings.TrimSpace(g.Item) != "" {
			return g.Item
		}
	}
	return ""
}

func (s *Service) hasCampaign(accountID string) bool {
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM entitlements WHERE account_id=? AND sku='campaign' AND active=1`, accountID).Scan(&n)
	return n > 0
}

/* ---------- 工具 ---------- */

// truncateRunes 按字符截断（campaign 内复用；不引入跨包依赖）。
func truncateRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

func head(ss []string, n int) []string {
	if len(ss) > n {
		return ss[:n]
	}
	return ss
}

func headReal(rs []jdRealItem, n int) []map[string]string {
	out := []map[string]string{}
	for i, r := range rs {
		if i >= n {
			break
		}
		out = append(out, map[string]string{"jd_says": r.JDSays, "actually_wants": r.ActuallyWants})
	}
	return out
}

func filterQ(qs []predictionItem, prob string, n int) []string {
	out := []string{}
	for _, q := range qs {
		if q.Probability == prob && !q.Struck {
			out = append(out, q.Question)
			if len(out) >= n {
				break
			}
		}
	}
	return out
}

func redAreas(cs []coverageItem) []map[string]string {
	out := []map[string]string{}
	for _, c := range cs {
		if c.Status == "red" {
			out = append(out, map[string]string{"area": c.Area, "detail": c.Detail})
		}
	}
	return out
}

func struckCount(qs []predictionItem) int {
	n := 0
	for _, q := range qs {
		if q.Struck {
			n++
		}
	}
	return n
}
