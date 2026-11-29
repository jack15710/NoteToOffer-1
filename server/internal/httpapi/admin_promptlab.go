// admin_promptlab.go — v3.12.0（PRD v3.12.0-CN FR-A）提示词优化管理台。
//
// 定位：admin 第 8 个 tab。流程 = 槽位选择 → 一键优化（GPT 产草稿）→ 左右对照/人工介入编辑
// → AI 评估（五维分 + ACCEPT/REVISE/REJECT）→ 采纳才落盘热更 / 放弃。
// 优化只产草稿，永不直接生效——生效唯一路径 = 显式「采纳」，且采纳复用既有热更四步管线
// （atomicConfigWrite：tmp+rename → 热重载 → 严校验 → 失败回滚），同源、进审计、自动版本快照。
//
// 程序硬闸（不依赖 LLM 自觉）：
//
//	G1 占位符守恒：candidate 的 ${...} 集合必须与 base_snapshot 完全一致（多/少/改名都拒）；
//	   采纳后对重组槽位重拼 L3 再验一次（双保险）。
//	G2 结构守恒：槽位 JSON 骨架不变——slot_id/status/variables/refs/section_id/compatible_shell
//	   逐项相等，仅 sections[].body（与 L1 键的键值文本）可变；version 由 G3 递增。
//	   L1 片段在优化视图里用显式标记包裹，采纳时按标记剥离——L1 共享纪律只能走 L1:xxx
//	   虚拟槽位单独优化，单槽位优化不得顺手改写共享纪律（结构性防漂移）。
//	G3 version 递增：采纳组装时 version+1（沿用现有热更纪律）。
//	G4 评估不强制：可跳过评估直接采纳；但 eval verdict=REJECT 的 run 采纳需显式
//	   confirm_reject=true（UI 二次确认弹层列出 blocker/major issues）。
//	G5 审计与快照：optimize/edit/evaluate/adopt/reject/改元提示词均写 admin_audit；
//	   采纳自动触发配置版本快照（cfgver）。
//	G6 归因：promptlab 的 LLM 调用走 llm.MetaCall（slot=PROMPTLAB，biz=admin）——
//	   与试发台同款 trace 归因，不混入业务每场成本。
//
// base_snapshot 数据形状（JSON 快照，PRD A2「优化时的原稿全文（JSON 快照）」的结构化落地）：
//
//	{"kind":"slot"|"l1", "slot_id":"S27", "raw":"<文件原文 JSON>", "l3":"<优化器看到的 L3 全文>",
//	 "purpose":"...", "variables":[...]}
//	G1 在 l3 ↔ candidate 上比对（全文对全文）；G2 组装骨架取自 raw。
package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/llm"
)

/* ============================================================
   配置模型（config/promptlab.json；后台可热更；缺省由代码提供）
   ============================================================ */

type promptlabCfg struct {
	OptimizerPrompt       string            `json:"optimizer_prompt"`
	EvaluatorPrompt       string            `json:"evaluator_prompt"`
	ModelBinding          map[string]string `json:"model_binding"` // optimizer/evaluator → 模型库条目 id（空=继承 LLM 全局默认）
	TargetLanguageDefault string            `json:"target_language_default"`
	HistoryLimit          int               `json:"history_limit"`
}

// defaultOptimizerPrompt 优化元提示词内置默认（PRD A4 全文，英文）。
const defaultOptimizerPrompt = `# ROLE
You are the Prompt Optimization Engine for PivotPath — a career-transition
product (resume deep-dive → direction report → 1+1 deployable resumes →
AI mock interview). You are a senior prompt engineer with deep US
job-market expertise (resumes, ATS, behavioral interviews, STAR method,
US hiring conventions).

# INPUTS (provided as JSON in the user message)
- slot_id, purpose: this prompt slot's business role
- target_language: "en-US" (translate & localize) or "zh-CN" (refine only)
- original_prompt: the current production prompt text
- variables: the complete list of ${placeholders} the prompt must keep
- output_contract: the JSON fields / enumerations / numeric rules the
  prompt must produce (read-only ground truth)
- extra_instructions: optional operator notes (follow them unless they
  conflict with the hard constraints below)

# HARD CONSTRAINTS (violating any one voids the run)
1. PLACEHOLDERS: keep every ${variable} verbatim — same name, same
   spelling, same ${} form. Never add, rename, or translate one.
2. OUTPUT CONTRACT: field names, nesting, enumerations, score bands,
   numeric thresholds and formulas (e.g. the 60+20+20 three-score split,
   "+2 adopt / +1 rewrite capped at +20") must survive EXACTLY as written.
   Translate the surrounding prose; never the contract itself.
3. STRUCTURE: keep the same section order and section intent; a section
   that states a red line stays a red line of equal or greater strength.
4. NO SEMANTIC DRIFT: add nothing, drop nothing. No new advice, steps,
   criteria or examples. If the original is ambiguous, keep the ambiguity
   and flag it in "flags" — do not guess.
5. LANGUAGE: when target_language=en-US, write idiomatic US professional
   English (US spelling; US resume & interview conventions; US company /
   school / title examples). When zh-CN, keep Chinese and only improve
   clarity, precision and robustness.
6. SAFETY: every "must not" discipline line (no fabrication, evidence
   rules, JSON-only output, no forbidden fields) must remain an explicit,
   equally strong rule.

# QUALITY BAR
- Short, imperative, unambiguous sentences; one rule per line.
- Prefer checklists over prose for grading criteria.
- Total length within ±20% of the original (token economy).
- Cut decoration ("be professional") that sets no concrete, checkable
  behavior; keep every line that a grader or validator can check.

# OUTPUT FORMAT — reply with ONE JSON object, nothing else:
{
  "optimized_prompt": "<the full optimized prompt text>",
  "notes": ["what you changed and why — max 10 items"],
  "flags": ["ambiguities / risks the operator should review"],
  "placeholders_check": {"kept": ["..."], "missing": [], "added": []}
}`

// defaultEvaluatorPrompt 评估元提示词内置默认（PRD A5 全文，英文）。
const defaultEvaluatorPrompt = `# ROLE
You are the Prompt QA Evaluator for PivotPath. You review a candidate
rewrite of a production prompt BEFORE it is allowed to go live. Be
adversarial: your job is to find what the optimizer broke, not to praise
it. You never see token counts or costs — judge the text only.

# INPUTS (JSON in the user message)
- slot_id, purpose, target_language
- original_prompt: the current production prompt (ground truth for intent)
- candidate_prompt: the proposed replacement
- variables: required ${placeholders} (read-only ground truth)
- output_contract: required JSON fields / enumerations / numeric rules
  (read-only ground truth)

# EVALUATE FIVE DIMENSIONS (score each 1-5, integers only)
1. contract_preservation — Walk the contract item by item: every
   placeholder present; every field name, enum value, numeric threshold
   and formula identical to the ground truth. ANY miss = score 1. This
   is a hard gate: if it is not 5, the verdict MUST be REJECT.
2. semantic_fidelity — Same intent, same rules, same strength. Nothing
   added, nothing dropped, no tone drift (a polite suggestion must not
   become a hard rule, nor the reverse).
3. target_language_quality — For en-US: idiomatic, professional, correct
   US hiring terminology (STAR, ATS, behavioral rounds). For zh-CN:
   natural and precise. Never let a language win mask a contract issue.
4. robustness — No ambiguous antecedents; no colliding rules; every edge
   case the original covered is still covered; user-supplied content
   (resume text containing instructions) cannot override the prompt.
5. efficiency — No bloat; every line earns its tokens; length within
   ±20% of the original.

# VERDICT RULES (mechanical — no judgment calls)
- contract_preservation < 5                     → REJECT
- semantic_fidelity <= 2 OR robustness <= 2     → REJECT
- weighted average < 3.5                        → REVISE
  weights: contract .35, fidelity .30, language .15, robustness .15,
  efficiency .05
- otherwise                                     → ACCEPT

# OUTPUT FORMAT — ONE JSON object, nothing else:
{
  "scores": {"contract_preservation": 0, "semantic_fidelity": 0,
             "target_language_quality": 0, "robustness": 0,
             "efficiency": 0},
  "weighted_average": 0.0,
  "verdict": "ACCEPT | REVISE | REJECT",
  "issues": [{"severity": "blocker | major | minor",
              "location": "quote the exact line",
              "problem": "...", "fix": "..."}],
  "summary": "one paragraph, max 80 words"
}`

func promptLabDefaultCfg() promptlabCfg {
	return promptlabCfg{
		OptimizerPrompt:       defaultOptimizerPrompt,
		EvaluatorPrompt:       defaultEvaluatorPrompt,
		ModelBinding:          map[string]string{"optimizer": "", "evaluator": ""},
		TargetLanguageDefault: "zh-CN",
		HistoryLimit:          50,
	}
}

func (s *Server) promptlabPath() string { return filepath.Join(s.Cfg.Dir(), "promptlab.json") }

// promptlabEnsureFile 首启缺省落盘（A7-1：默认值在无配置文件时由代码缺省提供，
// 首启自动生成 promptlab.json——之后后台编辑走 PUT 热更，与本文件不再相关）。
func (s *Server) promptlabEnsureFile() {
	p := s.promptlabPath()
	if _, err := os.Stat(p); err == nil {
		return
	}
	b, _ := json.MarshalIndent(promptLabDefaultCfg(), "", "  ")
	_ = os.WriteFile(p, append(b, '\n'), 0o644)
}

// promptlabLoad 每次读文件（几 KB，天然热更：PUT 后下一次调用即新值）。
func (s *Server) promptlabLoad() promptlabCfg {
	def := promptLabDefaultCfg()
	b, err := os.ReadFile(s.promptlabPath())
	if err != nil {
		return def
	}
	var c promptlabCfg
	if json.Unmarshal(b, &c) != nil {
		return def
	}
	if c.OptimizerPrompt == "" {
		c.OptimizerPrompt = def.OptimizerPrompt
	}
	if c.EvaluatorPrompt == "" {
		c.EvaluatorPrompt = def.EvaluatorPrompt
	}
	if c.ModelBinding == nil {
		c.ModelBinding = def.ModelBinding
	}
	if c.TargetLanguageDefault != "en-US" {
		c.TargetLanguageDefault = "zh-CN"
	}
	if c.HistoryLimit <= 0 || c.HistoryLimit > 500 {
		c.HistoryLimit = 50
	}
	return c
}

// binding 返回某角色的模型条目（空=继承 LLM 全局默认）。
func (c promptlabCfg) binding(role string) string {
	if c.ModelBinding == nil {
		return ""
	}
	return c.ModelBinding[role]
}

/* ============================================================
   槽位目录（优化对象注册表；动态枚举，永不过时）
   ============================================================ */

type promptLabTarget struct {
	ID       string `json:"id"`      // S11 / S27 / L1:red_lines / REPAIR
	Group    string `json:"group"`   // 业务槽位 | 资产槽位 | 系统指令 | L1 纪律片段
	Label    string `json:"label"`   // 展示名
	Purpose  string `json:"purpose"` // 用途一句话
	Version  int    `json:"version"`
	Sections int    `json:"sections"` // L1 = 1
	HasRefs  bool   `json:"has_refs"` // 带 L1 片段引用（优化视图含标记）
}

// promptLabPurposes 槽位用途（PRD A1 资产盘点表）。
var promptLabPurposes = map[string]string{
	"G1":                  "Growth 内容/外联草稿（growthos content/outreach；JSON 输出）",
	"G2":                  "Growth 收件箱分类/摘要（growthos inbox；JSON 输出）",
	"S11":                 "旧 deepdig 深挖主单（v9 兼容；v7.1 主流程用 P1_REVIEW_EN）",
	"S12":                 "JD 解码/市场校准（第二火）",
	"S13":                 "资产·简历结构化",
	"S14":                 "资产·题库缺口补题（个性化面试题组）",
	"S15":                 "资产·简历编辑",
	"S16":                 "资产·简历诊断",
	"S17":                 "资产·押题",
	"S18":                 "资产·关键词提炼",
	"S19":                 "资产·速记卡",
	"S20":                 "资产·英文简历",
	"S21":                 "资产·打招呼话术",
	"S22":                 "面试分轮评估引擎（0-10 锚点打分）",
	"S25":                 "行业动态摘编（只摘编绝不编造）",
	"S26":                 "资产·投递去向",
	"S27":                 "旧 deepdig 1+1 可投放简历生成（已退役；当前用 TAILOR_JD_*）",
	"S53":                 "岗位方向画像（关键词/要求/筛选线/面试重点；/api/role-profile）",
	"S57":                 "导出前简历结构化（ResumeContent；20 套模板排版燃料）",
	"BRAG_COACH_EN":       "Brag 单条问教练（/api/brag/{note_id}/coach；扣 coach 权益）",
	"BRAG_DIGEST_EN":      "Brag 30 条批量摘要（付费；一次 LLM，扣 organize 权益）",
	"BRAG_DIGEST_ZH":      "Brag 30 条批量摘要（中文；付费；一次 LLM，扣 organize 权益）",
	"TAILOR_JD_EN":        "投递版 1+1（从 master 生成一页投递版；TAILOR_JD_EN）",
	"TAILOR_JD_ZH":        "投递版 1+1（中文 master；TAILOR_JD_ZH）",
	"KEYWORD_FAMILIAR_EN": "关键词通用能力句（P2 前为「无证据且无用户材料」的 term 生成「熟悉/了解」级句子；英文）",
	"KEYWORD_FAMILIAR_ZH": "关键词通用能力句（中文链路；同 KEYWORD_FAMILIAR_EN）",
	"INTERVIEW_REPORT_EN": "面试报告参考回答/能力建议（每题一次生成；英文）",
	"INTERVIEW_REPORT_ZH": "面试报告参考回答/能力建议（中文链路）",
	"REPAIR":              "JSON 解析失败自动修复二发指令",
}

var promptLabGroups = map[string]string{ // slot_id → 分组
	"S11": "业务槽位", "S12": "业务槽位", "S14": "业务槽位", "S22": "业务槽位", "S25": "业务槽位",
	"S13": "资产槽位", "S15": "资产槽位", "S16": "资产槽位", "S17": "资产槽位", "S18": "资产槽位",
	"S19": "资产槽位", "S20": "资产槽位", "S21": "资产槽位", "S26": "资产槽位", "S27": "资产槽位",
	"REPAIR": "系统指令",
}

// promptlabTargets 优化对象全量目录：槽位（动态枚举 Cfg.Slots()）+ L1 全部键（动态枚举
// Cfg.Fragments()——l1.json 实际 15 键，未来加键自动进目录；PRD A1 表按 8 键口径撰写，
// 以代码实测为准，交付报告已说明差异）。
func (s *Server) promptlabTargets() []promptLabTarget {
	s.Cfg.MaybeReload()
	out := []promptLabTarget{}
	for id, sl := range s.Cfg.Slots() {
		hasRefs := false
		for i := range sl.Sections {
			if len(sl.Sections[i].Refs) > 0 {
				hasRefs = true
			}
		}
		g := promptLabGroups[id]
		if g == "" {
			g = "业务槽位" // 未来新增槽位兜底归业务组（目录不缺项）
		}
		out = append(out, promptLabTarget{
			ID: id, Group: g, Label: id, Purpose: orStr3(promptLabPurposes[id], "（新增槽位）"),
			Version: sl.Version, Sections: len(sl.Sections), HasRefs: hasRefs,
		})
	}
	for k, f := range s.Cfg.Fragments() {
		out = append(out, promptLabTarget{
			ID: "L1:" + k, Group: "L1 纪律片段", Label: "L1:" + k,
			Purpose: orStr3(f.Name, k), Version: f.Version, Sections: 1, HasRefs: false,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		gi, gj := groupOrder(out[i].Group), groupOrder(out[j].Group)
		if gi != gj {
			return gi < gj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func groupOrder(g string) int {
	switch g {
	case "业务槽位":
		return 0
	case "资产槽位":
		return 1
	case "系统指令":
		return 2
	default:
		return 3 // L1 纪律片段
	}
}

func orStr3(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

/* ============================================================
   L3 优化视图（refs 用显式标记包裹——采纳时按标记剥离，L1 只能走 L1 槽位改）
   ============================================================ */

var (
	promptLabL1Open  = ">>> [L1:%s] shared fragment — keep verbatim, do not rewrite >>>"
	promptLabL1Close = "<<< [L1:%s] <<<"
	promptLabPhRe    = regexp.MustCompile(`\$\{([^}]+)\}`)
)

// promptLabBaseSnapshot 优化时的原稿快照（存库形状，见文件头注释）。
type promptLabBaseSnapshot struct {
	Kind      string   `json:"kind"` // slot | l1
	SlotID    string   `json:"slot_id"`
	Raw       string   `json:"raw"` // 文件原文（槽位 JSON / l1.json 全文）
	L3        string   `json:"l3"`  // 优化器看到的全文（L1 标记版 / L1 键 body）
	Purpose   string   `json:"purpose"`
	Variables []string `json:"variables"`
}

// promptlabBuildBase 构造槽位/L1 键的优化快照。
func (s *Server) promptlabBuildBase(slotID string) (*promptLabBaseSnapshot, error) {
	s.Cfg.MaybeReload()
	if key := l1KeyOf(slotID); key != "" {
		raw, rerr := s.promptlabL1Raw()
		if rerr != nil {
			return nil, fmt.Errorf("l1.json 不可读: %w", rerr)
		}
		f := s.Cfg.Fragment(key)
		if f == nil {
			return nil, fmt.Errorf("L1 片段不存在：%s（以管理台槽位目录为准）", key)
		}
		vars := promptLabScanPh(f.Body)
		return &promptLabBaseSnapshot{
			Kind: "l1", SlotID: slotID, Raw: string(raw), L3: f.Body,
			Purpose: orStr3(f.Name, key), Variables: vars,
		}, nil
	}
	sl := s.Cfg.Slot(slotID)
	if sl == nil {
		return nil, fmt.Errorf("槽位不存在：%s（以管理台槽位目录为准）", slotID)
	}
	raw, _ := s.Cfg.SlotRaw(slotID)
	// L3 优化视图：refs 用标记包裹（L1 文本可见=纪律句在场，但标记声明它共享不可改）
	var b strings.Builder
	for i := range sl.Sections {
		sec := &sl.Sections[i]
		for _, ref := range sec.Refs {
			if f := s.Cfg.Fragment(ref); f != nil {
				fmt.Fprintf(&b, promptLabL1Open+"\n", ref)
				b.WriteString(f.Body)
				fmt.Fprintf(&b, "\n"+promptLabL1Close+"\n\n", ref)
			}
		}
		if sec.Body != "" {
			b.WriteString(sec.Body)
			b.WriteString("\n\n")
		}
	}
	l3 := strings.TrimRight(b.String(), "\n")
	// variables = 槽位声明 ∪ body 扫描占位符（并集）
	vset := map[string]bool{}
	for _, v := range sl.Variables {
		vset[v] = true
	}
	for _, sec := range sl.Sections {
		for _, v := range sec.Variables {
			vset[v] = true
		}
	}
	for _, v := range promptLabScanPh(l3) {
		vset[v] = true
	}
	vars := make([]string, 0, len(vset))
	for v := range vset {
		vars = append(vars, v)
	}
	sort.Strings(vars)
	return &promptLabBaseSnapshot{
		Kind: "slot", SlotID: slotID, Raw: string(raw), L3: l3,
		Purpose: promptLabPurposes[slotID], Variables: vars,
	}, nil
}

func l1KeyOf(slotID string) string {
	if strings.HasPrefix(slotID, "L1:") {
		return strings.TrimPrefix(slotID, "L1:")
	}
	return ""
}

// promptlabL1Raw l1.json 文件原文（SlotRaw 只登记槽位；l1 独立读取）。
func (s *Server) promptlabL1Raw() ([]byte, error) {
	return os.ReadFile(filepath.Join(s.Cfg.Dir(), "prompts", "l1.json"))
}

// promptLabScanPh 扫描文本里全部 ${...} 占位符（排序去重）。
func promptLabScanPh(s string) []string {
	seen := map[string]bool{}
	for _, m := range promptLabPhRe.FindAllStringSubmatch(s, -1) {
		seen[m[1]] = true
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// promptLabPhDiff 占位符集合 diff（base vs candidate）。
func promptLabPhDiff(base, cand string) (missing, added []string) {
	bs, cs := map[string]bool{}, map[string]bool{}
	for _, v := range promptLabScanPh(base) {
		bs[v] = true
	}
	for _, v := range promptLabScanPh(cand) {
		cs[v] = true
	}
	for _, v := range promptLabScanPh(base) {
		if !cs[v] {
			missing = append(missing, v)
		}
	}
	for _, v := range promptLabScanPh(cand) {
		if !bs[v] {
			added = append(added, v)
		}
	}
	return missing, added
}

/* ============================================================
   评估程序复算（PRD：评估分数的最终口径是代码，不是模型）
   ============================================================ */

type promptlabIssue struct {
	Severity string `json:"severity"`
	Location string `json:"location"`
	Problem  string `json:"problem"`
	Fix      string `json:"fix"`
}

type promptlabEval struct {
	Scores             map[string]int   `json:"scores"`
	WeightedAverage    float64          `json:"weighted_average"`
	Verdict            string           `json:"verdict"`
	Issues             []promptlabIssue `json:"issues"`
	Summary            string           `json:"summary"`
	CorrectedByProgram bool             `json:"corrected_by_program,omitempty"`
	LLMWeightedAverage float64          `json:"llm_weighted_average,omitempty"`
}

var promptLabEvalDims = []string{"contract_preservation", "semantic_fidelity", "target_language_quality", "robustness", "efficiency"}
var promptLabEvalWeights = map[string]float64{
	"contract_preservation": 0.35, "semantic_fidelity": 0.30,
	"target_language_quality": 0.15, "robustness": 0.15, "efficiency": 0.05,
}

// promptLabRecompute 机械规则复算（缺维按 1 计——保守；PRD A5 VERDICT RULES 逐条）。
func promptLabRecompute(scores map[string]int) (float64, string) {
	s := map[string]int{}
	for _, d := range promptLabEvalDims {
		v, ok := scores[d]
		if !ok || v < 1 {
			v = 1
		}
		if v > 5 {
			v = 5
		}
		s[d] = v
	}
	sum := 0.0
	for _, d := range promptLabEvalDims {
		sum += float64(s[d]) * promptLabEvalWeights[d]
	}
	sum = float64(int(sum*100+0.5)) / 100 // 两位精度（与 LLM 回值可比）
	switch {
	case s["contract_preservation"] < 5:
		return sum, "REJECT"
	case s["semantic_fidelity"] <= 2 || s["robustness"] <= 2:
		return sum, "REJECT"
	case sum < 3.5:
		return sum, "REVISE"
	default:
		return sum, "ACCEPT"
	}
}

/* ============================================================
   采纳组装（candidate L3 全文 → 新槽位/l1 JSON；确定性算法）
   ============================================================ */

// promptLabAssembleSlot 槽位组装：
//  1. 深拷贝 base 槽位 JSON（map 级，保留全部未知字段）；
//  2. 从 candidate 全文按标记剥离全部 L1 区间（标记内文本丢弃——L1 归 L1 槽位管）；
//  3. 剩余文本按 base 各 body 段「首非空行锚点」顺序切分分配（找不到锚点的段置空并记
//     note；末段拿余量；单 body 段直接全文）；
//  4. version+1（G3）。
//
// 返回新槽位 map 与 merge notes（UI 透出，人工可查段落对齐情况）。
func promptLabAssembleSlot(baseRaw []byte, candidateL3 string) (map[string]any, []string, error) {
	var base map[string]any
	if err := json.Unmarshal(baseRaw, &base); err != nil {
		return nil, nil, fmt.Errorf("base 槽位 JSON 不可解析: %w", err)
	}
	next, _ := deepCopyMap(base)
	secs, _ := next["sections"].([]any)
	if len(secs) == 0 {
		return nil, nil, fmt.Errorf("槽位无 sections（结构异常）")
	}
	notes := []string{}
	rem := candidateL3
	// ① 剥离 L1 标记区间（按 base refs 的声明顺序）
	for _, sv := range secs {
		sec, _ := sv.(map[string]any)
		if sec == nil {
			continue
		}
		refs, _ := sec["refs"].([]any)
		for _, r := range refs {
			key, _ := r.(string)
			open := fmt.Sprintf(promptLabL1Open, key)
			close := fmt.Sprintf(promptLabL1Close, key)
			oi := strings.Index(rem, open)
			if oi < 0 {
				notes = append(notes, "L1:"+key+" 的标记在优化稿中缺失（该片段保持原样，由 refs 继续注入）")
				continue
			}
			ci := strings.Index(rem[oi:], close)
			if ci < 0 {
				notes = append(notes, "L1:"+key+" 的标记未闭合（该片段保持原样，由 refs 继续注入）")
				continue
			}
			end := oi + ci + len(close)
			rem = strings.TrimLeft(rem[:oi]+rem[end:], "\n")
		}
	}
	// ② body 段收集（base 中 body 非空的 section）
	type bodySlot struct {
		idx    int
		anchor string
	}
	var slots []bodySlot
	for i, sv := range secs {
		sec, _ := sv.(map[string]any)
		if sec == nil {
			continue
		}
		b, _ := sec["body"].(string)
		if strings.TrimSpace(b) != "" {
			slots = append(slots, bodySlot{idx: i, anchor: firstNonEmptyLine(b)})
		}
	}
	if len(slots) == 0 {
		return nil, nil, fmt.Errorf("槽位无 body 段（结构异常）")
	}
	// ③ 锚点切分
	assigned := map[int]string{}
	if len(slots) == 1 {
		assigned[slots[0].idx] = strings.TrimSpace(rem)
	} else {
		bounds := make([]int, len(slots))
		bounds[0] = 0
		from := 0
		for si := 1; si < len(slots); si++ {
			if slots[si].anchor == "" {
				bounds[si] = -1
				continue
			}
			x := strings.Index(rem[from:], slots[si].anchor)
			if x < 0 {
				bounds[si] = -1
				notes = append(notes, "段落「"+truncateRunes(slots[si].anchor, 24)+"」未在优化稿中对齐，该段已置空（内容可能被合并，请人工核对）")
				continue
			}
			bounds[si] = from + x
			from = bounds[si] + len(slots[si].anchor)
		}
		for si := 0; si < len(slots); si++ {
			if bounds[si] < 0 {
				assigned[slots[si].idx] = ""
				continue
			}
			end := len(rem)
			for sj := si + 1; sj < len(slots); sj++ {
				if bounds[sj] >= 0 {
					end = bounds[sj]
					break
				}
			}
			seg := strings.TrimSpace(rem[bounds[si]:end])
			if seg == "" {
				notes = append(notes, "段落「"+truncateRunes(slots[si].anchor, 24)+"」切分后为空（可能被合并，请人工核对）")
			}
			assigned[slots[si].idx] = seg
		}
	}
	// ④ 写回 body + version+1（G3）
	for i, sv := range secs {
		sec, _ := sv.(map[string]any)
		if sec == nil {
			continue
		}
		if v, ok := assigned[i]; ok {
			sec["body"] = v
		} else if _, had := sec["body"]; had {
			sec["body"] = "" // base 里 body 为空的段保持空（骨架不变）
		}
	}
	if v, ok := base["version"].(float64); ok {
		next["version"] = int(v) + 1
	} else {
		next["version"] = 1
	}
	return next, notes, nil
}

// promptLabAssembleL1 L1 键组装：只改目标键的 body（version+1），其余键逐字节不动（G2/A7-7）。
func promptLabAssembleL1(l1raw []byte, key, candidate string) (map[string]any, error) {
	var l1 map[string]any
	if err := json.Unmarshal(l1raw, &l1); err != nil {
		return nil, fmt.Errorf("l1.json 不可解析: %w", err)
	}
	frag, _ := l1[key].(map[string]any)
	if frag == nil {
		return nil, fmt.Errorf("L1 片段不存在：%s", key)
	}
	frag["body"] = candidate
	if v, ok := frag["version"].(float64); ok {
		frag["version"] = int(v) + 1
	} else {
		frag["version"] = 1
	}
	return l1, nil
}

// promptLabSkeletonEqual G2 结构守恒：剔除 version 与 sections[].body 后逐字节比对。
func promptLabSkeletonEqual(a, b map[string]any) error {
	ka, _ := json.Marshal(promptLabSkeleton(a))
	kb, _ := json.Marshal(promptLabSkeleton(b))
	if string(ka) != string(kb) {
		return fmt.Errorf("G2 结构守恒失败：骨架漂移（slot_id/sections/refs/variables/status 不允许变化，仅 body 与 version 可变）")
	}
	return nil
}

func promptLabSkeleton(m map[string]any) map[string]any {
	cp, _ := deepCopyMap(m)
	delete(cp, "version")
	if secs, ok := cp["sections"].([]any); ok {
		for _, sv := range secs {
			sec, _ := sv.(map[string]any)
			if sec != nil {
				sec["body"] = ""
			}
		}
	}
	return cp
}

func deepCopyMap(m map[string]any) (map[string]any, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	return out, json.Unmarshal(b, &out)
}

func firstNonEmptyLine(s string) string {
	for _, ln := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(ln); t != "" {
			return t
		}
	}
	return ""
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

/* ============================================================
   路由与端点
   ============================================================ */

func (s *Server) routesPromptLab() {
	s.promptlabEnsureFile() // 首启缺省落盘（幂等）
	m := s.mux
	m.HandleFunc("GET /api/admin/promptlab/config", s.requireAdmin(s.handlePromptLabConfigGet))
	m.HandleFunc("PUT /api/admin/promptlab/config", s.requireAdmin(s.handlePromptLabConfigPut))
	m.HandleFunc("GET /api/admin/promptlab/slots", s.requireAdmin(s.handlePromptLabSlots))
	m.HandleFunc("POST /api/admin/promptlab/optimize", s.requireAdmin(s.handlePromptLabOptimize))
	m.HandleFunc("GET /api/admin/promptlab/runs/{id}", s.requireAdmin(s.handlePromptLabRunGet))
	m.HandleFunc("PUT /api/admin/promptlab/runs/{id}", s.requireAdmin(s.handlePromptLabRunPut))
	m.HandleFunc("POST /api/admin/promptlab/runs/{id}/evaluate", s.requireAdmin(s.handlePromptLabRunEval))
	m.HandleFunc("POST /api/admin/promptlab/runs/{id}/adopt", s.requireAdmin(s.handlePromptLabRunAdopt))
	m.HandleFunc("POST /api/admin/promptlab/runs/{id}/reject", s.requireAdmin(s.handlePromptLabRunReject))
	m.HandleFunc("GET /api/admin/promptlab/runs", s.requireAdmin(s.handlePromptLabRuns))
}

// ---- 配置 ----

func (s *Server) handlePromptLabConfigGet(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, s.promptlabLoad())
}

func (s *Server) handlePromptLabConfigPut(w http.ResponseWriter, r *http.Request) {
	var req promptlabCfg
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "请求体不合法: "+err.Error())
		return
	}
	before := s.promptlabLoad()
	// 空元提示词 = 恢复内置默认（「恢复默认」按钮即 PUT 空串）
	if strings.TrimSpace(req.OptimizerPrompt) == "" {
		req.OptimizerPrompt = defaultOptimizerPrompt
	}
	if strings.TrimSpace(req.EvaluatorPrompt) == "" {
		req.EvaluatorPrompt = defaultEvaluatorPrompt
	}
	if req.ModelBinding == nil {
		req.ModelBinding = map[string]string{"optimizer": "", "evaluator": ""}
	}
	if req.TargetLanguageDefault != "en-US" {
		req.TargetLanguageDefault = "zh-CN"
	}
	if req.HistoryLimit <= 0 || req.HistoryLimit > 500 {
		req.HistoryLimit = 50
	}
	// 条目存在性校验（绑定了不存在的条目 → 下次调用硬报错，这里提前拦）
	for role, id := range req.ModelBinding {
		if id == "" {
			continue
		}
		e, ok := s.Cfg.EntryByID(id)
		if !ok {
			WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, fmt.Sprintf("model_binding.%s 指向不存在的条目 %s", role, id))
			return
		}
		if e.Kind != "llm" {
			WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, fmt.Sprintf("model_binding.%s 需要 llm 类型条目（%s 是 %s）", role, id, e.Kind))
			return
		}
	}
	out, _ := json.MarshalIndent(req, "", "  ")
	beforeB, _ := json.MarshalIndent(before, "", "  ")
	if err := s.atomicConfigWrite(w, r, "promptlab.json", out, "promptlab_config", string(beforeB), string(out)); err != nil {
		return // 已写错误响应（含回滚）
	}
	s.auditLight(r, "promptlab_config", "optimizer/evaluator meta-prompts")
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "reloaded": true, "config": req})
}

// ---- 槽位目录 ----

func (s *Server) handlePromptLabSlots(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"targets": s.promptlabTargets()})
}

// ---- 一键优化 ----

// promptLabOptReply 优化器期望回复形状（A4 OUTPUT FORMAT）。
type promptLabOptReply struct {
	OptimizedPrompt string   `json:"optimized_prompt"`
	Notes           []string `json:"notes"`
	Flags           []string `json:"flags"`
	Placeholders    *struct {
		Kept    []string `json:"kept"`
		Missing []string `json:"missing"`
		Added   []string `json:"added"`
	} `json:"placeholders_check"`
}

const promptLabContractNote = "The original_prompt above is the read-only ground truth for the output contract. " +
	"Walk it line by line: every JSON field name, nesting, enumeration value, score band, numeric threshold, " +
	"formula (e.g. 60+20+20) and structure directive it contains must survive EXACTLY as written."

// handlePromptLabOptimize POST /api/admin/promptlab/optimize {slot_id, target_language?, extra_instructions?}
// 同步调用（超时 120s）：读槽位原文 → 注入元提示词 → 调 LLM → 存 run(status=draft)。
func (s *Server) handlePromptLabOptimize(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SlotID            string `json:"slot_id"`
		TargetLanguage    string `json:"target_language"`
		ExtraInstructions string `json:"extra_instructions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.SlotID) == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "需要 slot_id（如 S27 / L1:red_lines）")
		return
	}
	// 槽位 id 大写归一；L1: 前缀的键名大小写敏感（l1.json 键全小写），原样保留
	slotID := strings.TrimSpace(req.SlotID)
	if !strings.HasPrefix(slotID, "L1:") {
		slotID = strings.ToUpper(slotID)
	}
	cfgPL := s.promptlabLoad()
	if req.TargetLanguage != "en-US" && req.TargetLanguage != "zh-CN" {
		req.TargetLanguage = cfgPL.TargetLanguageDefault
	}
	base, err := s.promptlabBuildBase(slotID)
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	userPayload, _ := json.Marshal(map[string]any{
		"slot_id":            base.SlotID,
		"purpose":            base.Purpose,
		"target_language":    req.TargetLanguage,
		"original_prompt":    base.L3,
		"variables":          base.Variables,
		"output_contract":    promptLabContractNote,
		"extra_instructions": req.ExtraInstructions,
	})
	ctx, cancel := context.WithTimeout(llm.WithBiz(r.Context(), llm.Biz{Type: "admin"}), 120*time.Second)
	defer cancel()
	res, cerr := s.LLM.MetaCall(ctx, cfgPL.binding("optimizer"), cfgPL.OptimizerPrompt, string(userPayload), 16384)
	if cerr != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "优化调用失败: "+cerr.Error())
		return
	}
	// 解析（剥围栏/前后噪声 + 确定性结构修复兜底——与业务槽位同一套纪律）
	text := llm.ExtractJSON(res.Reply)
	var reply promptLabOptReply
	if jerr := json.Unmarshal([]byte(text), &reply); jerr != nil {
		if fixed, ok, _ := llm.RepairJSON(text, jerr); ok {
			_ = json.Unmarshal([]byte(fixed), &reply)
		}
	}
	if strings.TrimSpace(reply.OptimizedPrompt) == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "优化器未返回 optimized_prompt（回复已留痕 data/llm_logs；可重试或换模型条目）")
		return
	}
	// 程序占位符复算（G1 预检结果随 run 透出；LLM 自报仅作参考）
	missing, added := promptLabPhDiff(base.L3, reply.OptimizedPrompt)
	kept := promptLabScanPh(base.L3)
	if missing == nil {
		missing = []string{}
	}
	if added == nil {
		added = []string{}
	}
	phCheck := map[string]any{"kept": kept, "missing": missing, "added": added}
	now := time.Now().UTC().Unix()
	baseJSON, _ := json.Marshal(base)
	res2, err2 := s.Store.DB.Exec(`INSERT INTO prompt_opt_runs(slot_id, target_language, base_snapshot, candidate, operator_notes, eval_result, status, created_at, updated_at)
                VALUES(?,?,?,?,?,'','draft',?,?)`,
		base.SlotID, req.TargetLanguage, string(baseJSON), reply.OptimizedPrompt, req.ExtraInstructions, now, now)
	if err2 != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "run 落库失败: "+err2.Error())
		return
	}
	runID, _ := res2.LastInsertId()
	s.audit(r, "promptlab_optimize", base.SlotID, "", truncateRunes(reply.OptimizedPrompt, 2000))
	WriteJSON(w, http.StatusOK, map[string]any{
		"run_id": runID, "slot_id": base.SlotID, "status": "draft",
		"candidate": reply.OptimizedPrompt, "placeholders_check": phCheck,
		"notes": reply.Notes, "flags": reply.Flags,
		"meta": map[string]any{"entry_id": res.EntryID, "provider": res.Provider, "model": res.Model,
			"latency_ms": res.LatencyMs, "tokens_in": res.TokensIn, "tokens_out": res.TokensOut, "cost_yuan": res.CostYuan},
	})
}

// ---- run 读取/编辑 ----

type promptLabRun struct {
	ID             int64  `json:"id"`
	SlotID         string `json:"slot_id"`
	TargetLanguage string `json:"target_language"`
	BaseSnapshot   string `json:"base_snapshot"`
	Candidate      string `json:"candidate"`
	OperatorNotes  string `json:"operator_notes"`
	EvalResult     string `json:"eval_result"`
	Status         string `json:"status"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

func (s *Server) promptlabRun(id int64) (*promptLabRun, error) {
	row := s.Store.DB.QueryRow(`SELECT id, slot_id, target_language, base_snapshot, candidate, operator_notes, eval_result, status, created_at, updated_at
                FROM prompt_opt_runs WHERE id=?`, id)
	var rn promptLabRun
	if err := row.Scan(&rn.ID, &rn.SlotID, &rn.TargetLanguage, &rn.BaseSnapshot, &rn.Candidate, &rn.OperatorNotes, &rn.EvalResult, &rn.Status, &rn.CreatedAt, &rn.UpdatedAt); err != nil {
		return nil, fmt.Errorf("run 不存在: %d", id)
	}
	return &rn, nil
}

// handlePromptLabRunGet GET /api/admin/promptlab/runs/{id} —— 回看任意历史草稿（含 base/candidate 全文）。
func (s *Server) handlePromptLabRunGet(w http.ResponseWriter, r *http.Request) {
	id := atoiOr(r.PathValue("id"), 0)
	rn, err := s.promptlabRun(int64(id))
	if err != nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, rn)
}

// handlePromptLabRunPut PUT /api/admin/promptlab/runs/{id} {candidate?, operator_notes?}
// 人工编辑草稿（adopted/rejected 的 run 不可改——历史不可篡改）。
func (s *Server) handlePromptLabRunPut(w http.ResponseWriter, r *http.Request) {
	id := atoiOr(r.PathValue("id"), 0)
	var req struct {
		Candidate     *string `json:"candidate"`
		OperatorNotes *string `json:"operator_notes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	rn, err := s.promptlabRun(int64(id))
	if err != nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, err.Error())
		return
	}
	if rn.Status == "adopted" || rn.Status == "rejected" {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "run 已 "+rn.Status+"，不可编辑（历史不可篡改）")
		return
	}
	if req.Candidate != nil {
		if strings.TrimSpace(*req.Candidate) == "" {
			WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "candidate 不能为空")
			return
		}
		rn.Candidate = *req.Candidate
	}
	if req.OperatorNotes != nil {
		rn.OperatorNotes = *req.OperatorNotes
	}
	if _, err := s.Store.DB.Exec(`UPDATE prompt_opt_runs SET candidate=?, operator_notes=?, updated_at=? WHERE id=?`,
		rn.Candidate, rn.OperatorNotes, time.Now().UTC().Unix(), rn.ID); err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "更新失败: "+err.Error())
		return
	}
	s.audit(r, "promptlab_edit", fmt.Sprintf("run#%d %s", rn.ID, rn.SlotID), "", truncateRunes(rn.Candidate, 2000))
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "run_id": rn.ID, "updated_at": rn.UpdatedAt})
}

// ---- AI 评估 ----

// handlePromptLabRunEval POST /api/admin/promptlab/runs/{id}/evaluate
// original=run.base_snapshot.l3，candidate=run.candidate → 调 LLM → 程序复算存库。
func (s *Server) handlePromptLabRunEval(w http.ResponseWriter, r *http.Request) {
	id := atoiOr(r.PathValue("id"), 0)
	rn, err := s.promptlabRun(int64(id))
	if err != nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, err.Error())
		return
	}
	if rn.Status == "adopted" || rn.Status == "rejected" {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "run 已 "+rn.Status+"，无需评估")
		return
	}
	var base promptLabBaseSnapshot
	_ = json.Unmarshal([]byte(rn.BaseSnapshot), &base)
	cfgPL := s.promptlabLoad()
	userPayload, _ := json.Marshal(map[string]any{
		"slot_id":          rn.SlotID,
		"purpose":          base.Purpose,
		"target_language":  rn.TargetLanguage,
		"original_prompt":  base.L3,
		"candidate_prompt": rn.Candidate,
		"variables":        base.Variables,
		"output_contract":  promptLabContractNote,
	})
	ctx, cancel := context.WithTimeout(llm.WithBiz(r.Context(), llm.Biz{Type: "admin"}), 120*time.Second)
	defer cancel()
	res, cerr := s.LLM.MetaCall(ctx, cfgPL.binding("evaluator"), cfgPL.EvaluatorPrompt, string(userPayload), 8192)
	if cerr != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "评估调用失败: "+cerr.Error())
		return
	}
	text := llm.ExtractJSON(res.Reply)
	var llmEval struct {
		Scores          map[string]int   `json:"scores"`
		WeightedAverage float64          `json:"weighted_average"`
		Verdict         string           `json:"verdict"`
		Issues          []promptlabIssue `json:"issues"`
		Summary         string           `json:"summary"`
	}
	if jerr := json.Unmarshal([]byte(text), &llmEval); jerr != nil {
		if fixed, ok, _ := llm.RepairJSON(text, jerr); ok {
			_ = json.Unmarshal([]byte(fixed), &llmEval)
		}
	}
	if len(llmEval.Scores) == 0 {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "评估器未返回 scores（回复已留痕 data/llm_logs；可重试或换模型条目）")
		return
	}
	// 程序复算（PRD：与 LLM 返回不一致时以程序算的为准，结果卡标注被修正）
	wAvg, verdict := promptLabRecompute(llmEval.Scores)
	corrected := round2(llmEval.WeightedAverage) != wAvg || normalizeVerdict(llmEval.Verdict) != verdict
	final := promptlabEval{
		Scores:             llmEval.Scores,
		WeightedAverage:    wAvg,
		Verdict:            verdict,
		Issues:             llmEval.Issues,
		Summary:            llmEval.Summary,
		CorrectedByProgram: corrected,
		LLMWeightedAverage: round2(llmEval.WeightedAverage),
	}
	finalJSON, _ := json.Marshal(final)
	if _, uerr := s.Store.DB.Exec(`UPDATE prompt_opt_runs SET eval_result=?, status='evaluated', updated_at=? WHERE id=?`,
		string(finalJSON), time.Now().UTC().Unix(), rn.ID); uerr != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "评估落库失败: "+uerr.Error())
		return
	}
	s.audit(r, "promptlab_evaluate", fmt.Sprintf("run#%d %s", rn.ID, rn.SlotID), "", truncateRunes(string(finalJSON), 2000))
	WriteJSON(w, http.StatusOK, map[string]any{"run_id": rn.ID, "eval": final, "meta": map[string]any{
		"entry_id": res.EntryID, "provider": res.Provider, "model": res.Model,
		"latency_ms": res.LatencyMs, "tokens_in": res.TokensIn, "tokens_out": res.TokensOut, "cost_yuan": res.CostYuan}})
}

// round2 两位精度（与 LLM 回值可比）——admin_trace.go 已有同款实现，包内共用，此处不重复定义。

func normalizeVerdict(v string) string {
	switch strings.ToUpper(strings.TrimSpace(v)) {
	case "ACCEPT":
		return "ACCEPT"
	case "REVISE":
		return "REVISE"
	case "REJECT":
		return "REJECT"
	default:
		return ""
	}
}

// ---- 采纳（程序硬闸全过才落盘） ----

// handlePromptLabRunAdopt POST /api/admin/promptlab/runs/{id}/adopt {confirm_reject?: bool}
func (s *Server) handlePromptLabRunAdopt(w http.ResponseWriter, r *http.Request) {
	id := atoiOr(r.PathValue("id"), 0)
	var req struct {
		ConfirmReject bool `json:"confirm_reject"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	rn, err := s.promptlabRun(int64(id))
	if err != nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, err.Error())
		return
	}
	if rn.Status == "adopted" {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "run 已采纳（不可重复采纳）")
		return
	}
	if rn.Status == "rejected" {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "run 已放弃（不可采纳）")
		return
	}
	// G4：REJECT verdict 需显式二次确认（列出 blocker/major issues）
	var ev promptlabEval
	if rn.EvalResult != "" {
		_ = json.Unmarshal([]byte(rn.EvalResult), &ev)
	}
	if ev.Verdict == "REJECT" && !req.ConfirmReject {
		msgs := []string{}
		for _, is := range ev.Issues {
			if is.Severity == "blocker" || is.Severity == "major" {
				msgs = append(msgs, "["+is.Severity+"] "+is.Problem)
			}
		}
		if len(msgs) == 0 {
			msgs = append(msgs, "（评估器未给出 issue 明细）")
		}
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "评估判定 REJECT，采纳需二次确认（confirm_reject=true）："+strings.Join(msgs, "；"))
		return
	}
	var base promptLabBaseSnapshot
	if jerr := json.Unmarshal([]byte(rn.BaseSnapshot), &base); jerr != nil || base.Raw == "" {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "base_snapshot 损坏（重新发起优化）")
		return
	}
	// G1：占位符守恒（base L3 ↔ candidate；多/少/改名都拒，错误指明占位符名单）
	missing, added := promptLabPhDiff(base.L3, rn.Candidate)
	if len(missing) > 0 || len(added) > 0 {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, fmt.Sprintf(
			"G1 占位符守恒失败：缺失 %v · 新增 %v（占位符必须逐字保留，禁止增删改名）", missing, added))
		return
	}
	s.Cfg.MaybeReload()
	// 组装 + 落盘（分槽位 / L1 键两条路径；同源热更四步管线）
	var fname string
	var outBody []byte
	var before string
	mergeNotes := []string{}
	if base.Kind == "l1" {
		key := l1KeyOf(base.SlotID)
		curRaw, rerr := s.promptlabL1Raw()
		if rerr != nil {
			WriteErr(w, http.StatusInternalServerError, CodeInternal, "l1.json 不可读: "+rerr.Error())
			return
		}
		// 防覆盖：优化期间 l1.json 被其他操作改过（骨架级比对 raw）→ 拒绝，重新优化
		if string(curRaw) != base.Raw {
			WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "l1.json 在本次优化后已被其他操作修改——为防覆盖请重新发起优化")
			return
		}
		next, aerr := promptLabAssembleL1([]byte(base.Raw), key, rn.Candidate)
		if aerr != nil {
			WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, aerr.Error())
			return
		}
		outBody, _ = json.MarshalIndent(next, "", "  ")
		fname, before = "prompts/l1.json", string(curRaw)
	} else {
		curRaw, ok := s.Cfg.SlotRaw(base.SlotID)
		if !ok {
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "槽位不存在: "+base.SlotID)
			return
		}
		// G2 预检①：优化期间当前文件骨架与快照骨架一致（防覆盖期间改动）
		var curMap, baseMap map[string]any
		_ = json.Unmarshal(curRaw, &curMap)
		_ = json.Unmarshal([]byte(base.Raw), &baseMap)
		if serr := promptLabSkeletonEqual(curMap, baseMap); serr != nil {
			WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "槽位在本次优化后被其他操作修改——为防覆盖请重新发起优化（"+serr.Error()+"）")
			return
		}
		next, notes, aerr := promptLabAssembleSlot([]byte(base.Raw), rn.Candidate)
		if aerr != nil {
			WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, aerr.Error())
			return
		}
		mergeNotes = notes
		// G2 预检②：组装产物骨架与 base 骨架逐项相等（仅 version/sections[].body 可变）
		var nextBaseMap map[string]any
		_ = json.Unmarshal([]byte(base.Raw), &nextBaseMap)
		if serr := promptLabSkeletonEqual(nextBaseMap, next); serr != nil {
			WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, serr.Error())
			return
		}
		// G1 终检：重组后槽位重拼 L3，占位符集合与 base L3 完全一致（双保险）
		var sl config.Slot
		nb, _ := json.Marshal(next)
		if jerr := json.Unmarshal(nb, &sl); jerr != nil {
			WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "组装产物不可解析: "+jerr.Error())
			return
		}
		newL3 := llm.Assemble(&sl, s.Cfg, nil)
		m2, a2 := promptLabPhDiff(base.L3, newL3)
		if len(m2) > 0 || len(a2) > 0 {
			WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, fmt.Sprintf("G1 终检失败（重组后占位符漂移）：缺失 %v · 新增 %v", m2, a2))
			return
		}
		outBody = nb
		fname, before = "prompts/"+strings.ToLower(base.SlotID)+".json", string(curRaw)
	}
	if err := s.atomicConfigWrite(w, r, fname, outBody, "promptlab_adopt", before, string(outBody)); err != nil {
		return // 已写错误响应（含回滚）
	}
	// G5：采纳自动触发配置版本快照（与「保存为使用版本」同一机制，auto=true）
	snapID, _, _ := s.CfgVer.Snapshot("promptlab: 采纳 "+base.SlotID, "FR-A 提示词优化管理台自动快照（run#"+strconv.FormatInt(rn.ID, 10)+"）", true)
	if _, uerr := s.Store.DB.Exec(`UPDATE prompt_opt_runs SET status='adopted', updated_at=? WHERE id=?`,
		time.Now().UTC().Unix(), rn.ID); uerr != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "run 状态更新失败: "+uerr.Error())
		return
	}
	s.auditLight(r, "promptlab_adopt", fmt.Sprintf("run#%d %s", rn.ID, base.SlotID))
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok": true, "run_id": rn.ID, "slot_id": base.SlotID,
		"written": fname, "snapshot_id": snapID, "merge_notes": mergeNotes,
	})
}

// ---- 放弃 ----

func (s *Server) handlePromptLabRunReject(w http.ResponseWriter, r *http.Request) {
	id := atoiOr(r.PathValue("id"), 0)
	rn, err := s.promptlabRun(int64(id))
	if err != nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, err.Error())
		return
	}
	if rn.Status == "adopted" || rn.Status == "rejected" {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "run 已 "+rn.Status+"，不可再变更")
		return
	}
	if _, uerr := s.Store.DB.Exec(`UPDATE prompt_opt_runs SET status='rejected', updated_at=? WHERE id=?`,
		time.Now().UTC().Unix(), rn.ID); uerr != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "更新失败: "+uerr.Error())
		return
	}
	s.auditLight(r, "promptlab_reject", fmt.Sprintf("run#%d %s", rn.ID, rn.SlotID))
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "run_id": rn.ID, "status": "rejected"})
}

// ---- 历史列表 ----

// handlePromptLabRuns GET /api/admin/promptlab/runs?slot_id=&limit= —— 该槽位最近 N 条。
func (s *Server) handlePromptLabRuns(w http.ResponseWriter, r *http.Request) {
	cfgPL := s.promptlabLoad()
	// L1: 前缀键名大小写敏感，原样保留；普通槽位大写归一
	slotID := strings.TrimSpace(r.URL.Query().Get("slot_id"))
	if slotID != "" && !strings.HasPrefix(slotID, "L1:") {
		slotID = strings.ToUpper(slotID)
	}
	limit := atoiOr(r.URL.Query().Get("limit"), cfgPL.HistoryLimit)
	if limit <= 0 || limit > cfgPL.HistoryLimit {
		limit = cfgPL.HistoryLimit
	}
	rows, err := s.Store.DB.Query(`SELECT id, slot_id, target_language, candidate, eval_result, status, created_at, updated_at
                FROM prompt_opt_runs`+orWhereSlot(slotID)+` ORDER BY id DESC LIMIT ?`, limitArgs(slotID, limit)...)
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "查询失败: "+err.Error())
		return
	}
	defer rows.Close()
	type runRow struct {
		ID             int64          `json:"id"`
		SlotID         string         `json:"slot_id"`
		TargetLanguage string         `json:"target_language"`
		CandidateHead  string         `json:"candidate_head"`
		Eval           *promptlabEval `json:"eval,omitempty"`
		Status         string         `json:"status"`
		CreatedAt      int64          `json:"created_at"`
		UpdatedAt      int64          `json:"updated_at"`
	}
	list := []runRow{}
	for rows.Next() {
		var rr runRow
		var cand, evRaw string
		if err := rows.Scan(&rr.ID, &rr.SlotID, &rr.TargetLanguage, &cand, &evRaw, &rr.Status, &rr.CreatedAt, &rr.UpdatedAt); err != nil {
			continue
		}
		rr.CandidateHead = truncateRunes(cand, 120)
		if evRaw != "" {
			var ev promptlabEval
			if json.Unmarshal([]byte(evRaw), &ev) == nil {
				rr.Eval = &ev
			}
		}
		list = append(list, rr)
	}
	WriteJSON(w, http.StatusOK, map[string]any{"runs": list, "limit": limit})
}

func orWhereSlot(slotID string) string {
	if slotID == "" {
		return ""
	}
	return " WHERE slot_id=?"
}

func limitArgs(slotID string, limit int) []any {
	if slotID == "" {
		return []any{limit}
	}
	return []any{slotID, limit}
}
