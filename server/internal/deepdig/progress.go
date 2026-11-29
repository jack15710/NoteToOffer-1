// progress.go — v3.11.0 PRD v1.5 FR-B：深挖等待页真实进度。
//
// 设计（与 PRD 2.2/2.3 对齐）：
//
//      · 进度服务端权威：progress = Σ已完成段权重 + (chars_out/chars_expected)×当前段权重；
//        运行中封顶 97（reported 一律 100；chars 超预期按 1 计——只进不退，拒收重生成的
//        输出继续累计在同一计数器上，进度天然不回退）；
//      · 阶段键沿用 public.json flow.deepdig_phases 六键 + 本地段 submit；执行序 =
//        submit → S11 流式（fingerprint→directions→gaps→draft 按字符占比推进标签）→
//        S12（resume_only=评分校准·市场校准轻量版 / jd_resume=JD 三层解码）；
//      · chars_expected：server.json deepdig.progress_chars 覆盖 → 历史中位
//        （llm_calls 最近 20 条 ok 记录 tokens_out 中位 ×4，与记账同口径）→ 冷启动缺省
//        S11=12000 / S12=4000（固定分母会让进度常年停 30% 或提前顶格——不同简历输出差数倍）；
//      · 权重表 server.json deepdig.progress_weights 后台热更；按模式归一化
//        （resume_only 恰 100；jd_resume 含 jd_decode 合计 110 → 等比缩放）。
package deepdig

import (
        "sort"
        "sync"
        "time"

        "pivotpath/server/internal/config"
        "pivotpath/server/internal/llm"
)

/* ---------- 阶段模型 ---------- */

// defaultStageLabels 阶段中文标签（public.json flow.stage_labels 可热更覆盖）
var defaultStageLabels = map[string]string{
        "submit":      "读取简历",
        "fingerprint": "指纹提取",
        "directions":  "双评分与方向",
        "gaps":        "差距清单",
        "scoring":     "评分校准",
        "draft":       "组装简历",
        "jd_decode":   "JD 三层解码",
        // v5.0 段二（FR-50-21：意见卡流式生成——P50-03 微字「修改建议正在细化」的数据源状态）
        "s35_cards":   "修改建议生成",
        // v4.0 圆桌评议五阶段（§5.4：stage label = 角色头衔——与圆桌座位/角色卡同源）
        "rt_ai_screen":          "AI 初筛 · 关键词扫描",
        "rt_hr":                "HR 经理 · 8 年科技行业招聘",
        "rt_junior_interviewer": "初级面试官 · 技术面",
        "rt_hiring_manager":     "用人经理 · 业务负责人",
        "rt_executive":          "高层 · 拍板人",
}

// rtStageKeys 圆桌五阶段键（流水线序）
var rtStageKeys = []string{"rt_ai_screen", "rt_hr", "rt_junior_interviewer", "rt_hiring_manager", "rt_executive"}

// stageList 模式 → 展示阶段序列（含首项 submit「读取简历」——提交即 ✓；jd 模式尾项 jd_decode；
// v4.0：draft 与 S12 之间内嵌五角色评议阶段）
func stageList(mode string) []string {
        keys := []string{"submit", "fingerprint", "directions", "gaps", "draft"}
        keys = append(keys, rtStageKeys...)
        if mode == "jd_resume" {
                keys = append(keys, "jd_decode")
                return append(keys, "s35_cards") // v5.0 段二权重段（04 §5 进度权重表增列，纯加法）
        }
        keys = append(keys, "scoring")
        return append(keys, "s35_cards")
}

// stageLabels 标签表（配置覆盖 + 缺省兜底）
func (s *Service) stageLabels() map[string]string {
        out := make(map[string]string, len(defaultStageLabels))
        for k, v := range defaultStageLabels {
                out[k] = v
        }
        if m, ok := s.Cfg.Flow("stage_labels").(map[string]any); ok {
                for k, v := range m {
                        if sv, ok := v.(string); ok && sv != "" {
                                out[k] = sv
                        }
                }
        }
        return out
}

/* ---------- 内存进度跟踪（运行中单） ---------- */

// digProg 单个进行中深挖的实时进度（内存态；服务重启后 running 单成为孤儿——
// LatestState 按 DB state 给阶段级粗进度，10 分钟幂等窗口自然兜底）
type digProg struct {
        mu      sync.Mutex
        stage   string            // 显式阶段键（draft=S11 后处理 / scoring|jd_decode=S12 运行中；空=S11 流式中）
        counter *llm.CharsCounter // 当前 LLM 调用的流式计数器（S11/S12 各挂各的；拒收重生成复用同计数器=进度不回退）
        started time.Time
}

type progTracker struct {
        mu sync.Mutex
        m  map[string]*digProg
}

func newProgTracker() *progTracker { return &progTracker{m: map[string]*digProg{}} }

func (t *progTracker) begin(digID string) {
        t.mu.Lock()
        defer t.mu.Unlock()
        t.m[digID] = &digProg{stage: "fingerprint", started: time.Now()}
}

func (t *progTracker) stage(digID, stage string) {
        t.mu.Lock()
        defer t.mu.Unlock()
        if p, ok := t.m[digID]; ok {
                p.mu.Lock()
                p.stage = stage
                p.mu.Unlock()
        }
}

func (t *progTracker) setCounter(digID string, c *llm.CharsCounter) {
        t.mu.Lock()
        defer t.mu.Unlock()
        if p, ok := t.m[digID]; ok {
                p.mu.Lock()
                p.counter = c
                p.mu.Unlock()
        }
}

func (t *progTracker) end(digID string) {
        t.mu.Lock()
        defer t.mu.Unlock()
        delete(t.m, digID)
}

// snapshot 取当前进度快照（counter 读数即时、无锁竞争——atomic）
func (t *progTracker) snapshot(digID string) (stage string, chars int64, ok bool) {
        t.mu.Lock()
        p, exists := t.m[digID]
        t.mu.Unlock()
        if !exists {
                return "", 0, false
        }
        p.mu.Lock()
        stage, c := p.stage, p.counter
        p.mu.Unlock()
        if c == nil {
                return stage, 0, true
        }
        return stage, c.Load(), true
}

/* ---------- 进度计算（纯函数，单测覆盖） ---------- */

// progressCalc 运行中单的进度（0-97 封顶）+ 展示阶段键 + 1-based 阶段序号。
// explicitStage 非空 = 显式阶段（"draft"=S11 落库后处理；"scoring"/"jd_decode"=S12 运行中）；
// 空 = S11 流式中（按 chars/expected 在 S11 段内推进，阶段标签按累计权重阈值推导）。
// s12Chars/s12Expected 仅在 S12 段有意义（S11 段传 0/0）。
func progressCalc(w config.DeepDigProgressWeights, mode, explicitStage string, chars, expected int) (progress int, stage string, index int) {
        keys := stageList(mode)
        // 归一化权重（v4.0：S11 段 45 / S30 段 35 / S12 段 20——按模式内 jd_decode 与 scoring 均衡缩放）
        var s12W float64
        if mode == "jd_resume" {
                s12W = w.JDDecode
        } else {
                s12W = w.Scoring
        }
        total := w.Submit + w.Fingerprint + w.Directions + w.Gaps + w.Draft + w.Roundtable + s12W
        if total <= 0 {
                total = 100
        }
        scale := 100.0 / total
        sub := w.Submit * scale
        fp := w.Fingerprint * scale
        dir := w.Directions * scale
        gaps := w.Gaps * scale
        draft := w.Draft * scale
        rt := w.Roundtable * scale
        s12 := s12W * scale
        s11Band := fp + dir + gaps + draft

        frac := 0.0
        if expected > 0 {
                frac = float64(chars) / float64(expected)
                if frac > 1 {
                        frac = 1 // 超预期按 1 计——只进不退
                }
        }

        var raw float64
        switch explicitStage {
        case "scoring", "jd_decode": // S12 运行中
                raw = sub + s11Band + rt + s12*frac
                stage = explicitStage
        case "roundtable": // v4.0：S30 运行中——五角色阶段按字符占比在段内推进（stage label = 角色头衔）
                raw = sub + s11Band + rt*frac
                x := rt * frac
                idx := int(x / (rt / float64(len(rtStageKeys))))
                if idx >= len(rtStageKeys) {
                        idx = len(rtStageKeys) - 1
                }
                stage = rtStageKeys[idx]
        case "roundtable_done": // v4.0：S30 已落库（S12 未起）
                raw = sub + s11Band + rt
                stage = rtStageKeys[len(rtStageKeys)-1]
        case "draft": // S11 已完成（后处理/落库/等待 S30）
                raw = sub + s11Band
                stage = "draft"
        default: // S11 流式中：阶段标签按字符占比在段内推进
                x := s11Band * frac
                raw = sub + x
                switch {
                case chars <= 0:
                        stage = "fingerprint"
                case x <= fp:
                        stage = "fingerprint"
                case x <= fp+dir:
                        stage = "directions"
                case x <= fp+dir+gaps:
                        stage = "gaps"
                default:
                        stage = "draft"
                }
        }
        if raw > 97 {
                raw = 97 // 运行中封顶（reported 由 LatestState 置 100）
        }
        if raw < 0 {
                raw = 0
        }
        for i, k := range keys {
                if k == stage {
                        index = i + 1
                        break
                }
        }
        if index == 0 {
                index = 1
        }
        return int(raw), stage, index
}

/* ---------- chars_expected（否决固定 6000：配置覆盖 → 历史中位 → 冷启动缺省） ---------- */

type charsExpCache struct {
        mu     sync.Mutex
        at     time.Time
        s11    int
        s12    int
        s11Set bool
        s12Set bool
}

// charsExpected 每阶段预期字符数。三级来源：
// ① server.json deepdig.progress_chars（>0 生效，后台热更）；
// ② 历史中位：llm_calls 最近 20 条 ok 记录 tokens_out 中位 ×4（与 llm 记账同口径 4 字符≈1 token；5 分钟缓存）；
// ③ 冷启动缺省：S11=12000 / S12=4000（QA 实测 glm-5.3 S11 主单 tokens_out 89,347/15 次 ≈ 5,957 tokens ≈ 23.8k 字符——
//
//      取 12000 为保守下沿，配合 97 封顶与 iOS 防冻爬升不会冻结）。
func (s *Service) charsExpected(slot string) int {
        dd := s.Cfg.Server().DeepDig
        if slot == "S11" {
                if v := dd.ProgressChars.S11; v > 0 {
                        return v
                }
        }
        if slot == "S12" {
                if v := dd.ProgressChars.S12; v > 0 {
                        return v
                }
        }
        if slot == "S30" {
                if v := dd.ProgressChars.S30; v > 0 {
                        return v
                }
        }
        // 历史中位（缓存 5 分钟）
        s.expMu.Lock()
        if time.Since(s.expAt) < 5*time.Minute {
                v11, v12, ok11, ok12 := s.expS11, s.expS12, s.expS11Set, s.expS12Set
                s.expMu.Unlock()
                if slot == "S11" && ok11 {
                        return v11
                }
                if slot == "S12" && ok12 {
                        return v12
                }
                return coldChars(slot)
        }
        s.expMu.Unlock()
        // 重新计算（双查各一次，避免互相覆盖缓存）
        if slot == "S11" {
                v := s.medianChars("S11")
                s.expMu.Lock()
                s.expS11, s.expS11Set, s.expAt = v, true, time.Now()
                s.expMu.Unlock()
                return v
        }
        v := s.medianChars("S12")
        s.expMu.Lock()
        s.expS12, s.expS12Set, s.expAt = v, true, time.Now()
        s.expMu.Unlock()
        return v
}

func coldChars(slot string) int {
        if slot == "S11" {
                return 12000
        }
        if slot == "S30" {
                return 9000 // v4.0：五角色意见产物冷启动缺省
        }
        return 4000
}

// medianChars 历史中位字符数（tokens_out×4；样本不足 3 条回落冷启动缺省）
func (s *Service) medianChars(slot string) int {
        rows, err := s.DB.Query(`SELECT tokens_out FROM llm_calls WHERE slot=? AND ok=1 ORDER BY id DESC LIMIT 20`, slot)
        if err != nil {
                return coldChars(slot)
        }
        defer rows.Close()
        var toks []int
        for rows.Next() {
                var t int
                if rows.Scan(&t) == nil && t > 0 {
                        toks = append(toks, t)
                }
        }
        if len(toks) < 3 {
                return coldChars(slot)
        }
        sort.Ints(toks)
        med := toks[len(toks)/2]
        v := med * 4
        if v < 1000 {
                return coldChars(slot)
        }
        return v
}
