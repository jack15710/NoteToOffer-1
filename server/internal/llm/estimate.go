// estimate.go — 每场成本测算器（v3.9 工作流版：选定方案即可见，不等真实跑量）。
//
// 需求口径：我选定了方案以后……使用这个版本面试以及简历挖掘的每场成本是多少这个要
// 算出来。真实账本（llm_calls 按版本×业务聚合）要跑过才有；测算器用"标准场次 token
// 结构 × 该版本的路由 × 价目表"立即算出每场成本——切换方案前就能比价。
//
// v3.9 变化：
//   - LLM 槽位路由唯一来源 = 工作流（workflow.nodes[slot] 节点绑定 → workflow.defaults
//     全局默认 → 未配置即未配置），与 Manager.resolveRoute 同规则；
//   - 语音轨按 iv_tts / iv_asr 节点解析：选「端侧」条目 → 语音成本 0（App 本地处理）；
//     选云端条目 → 按条目价算；未绑定 → 沿用旧全局供应商口径。
//
// 口径透明：测算条目（每槽位几次调用 / miss / cached / out）随响应完整下发，
// server.json model.cost_profile 可覆盖内置默认口径。
//
// v3.9.13：旧路由链（mock 开关 / routes / default_route / names）已移除——未配置节点
// 测算列明「未配置」并按 0 元计，绝不隐式套用任何默认模型。
package llm

import (
        "strings"

        "pivotpath/server/internal/config"
)

/* ---------- 内置标准口径（产品主流动线结构；可在 server.json 覆盖） ---------- */

func defaultCostProfile() config.CostProfileCfg {
        return config.CostProfileCfg{
                // 一场标准面试（type=standard，6 题）：S14 出题 1 次；S22 分轮评估 2 次
                // （简历+JD 前缀 ≈2400 tok 场内复用命中，每轮只付 qa_pairs 尾部 ≈1200 tok 全价）
                Interview: []config.ProfileCall{
                        {Slot: "S14", Calls: 1, MissTokens: 3000, CachedTokens: 0, OutTokens: 1500},
                        {Slot: "S22", Calls: 2, MissTokens: 1200, CachedTokens: 2400, OutTokens: 1600},
                },
                // 一次简历深挖：S11 主产出（旗舰档）+ S12 方向卡
                DeepDig: []config.ProfileCall{
                        {Slot: "S11", Calls: 1, MissTokens: 6000, CachedTokens: 0, OutTokens: 6000},
                        {Slot: "S12", Calls: 1, MissTokens: 2500, CachedTokens: 0, OutTokens: 1200},
                },
                // 高品质冲刺包云语音轨：15 分钟转写 + ~1500 字合成（日常端侧零成本不测）
                SprintVoice: config.SprintVoice{ASRSeconds: 900, TTSChars: 1500},
        }
}

func profileOr(p config.CostProfileCfg) config.CostProfileCfg {
        if len(p.Interview) == 0 {
                p.Interview = defaultCostProfile().Interview
        }
        if len(p.DeepDig) == 0 {
                p.DeepDig = defaultCostProfile().DeepDig
        }
        if p.SprintVoice.ASRSeconds == 0 && p.SprintVoice.TTSChars == 0 {
                p.SprintVoice = defaultCostProfile().SprintVoice
        }
        return p
}

/* ---------- 静态路由解析（与 Manager.resolveRoute 同规则，但不依赖运行态 Manager——
   测算对象可以是编辑区草稿/历史版本快照） ---------- */

type staticRoute struct {
        Provider string
        Model    string
        Entry    *config.ModelEntry // 工作流绑定/全局默认解析出的条目（nil=未配置）
}

// nodeKindOf 节点类型（槽位不在目录 → llm；iv_tts/iv_asr 在目录）
func nodeKindOf(node string) string {
        if d, ok := config.NodeDescByID(node); ok {
                return d.Kind
        }
        return "llm"
}

// entryOf 静态查条目（id + 未禁用）
func entryOf(sc config.ServerConfig, id string) (config.ModelEntry, bool) {
        for i := range sc.Registry.Models {
                e := sc.Registry.Models[i]
                if e.ID == id && !e.Disabled {
                        return e, true
                }
        }
        return config.ModelEntry{}, false
}

// resolveStatic 静态解析（与 Manager.resolveRoute 同规则）：节点显式绑定 → 全局默认（v3.9.1）
// → 未配置（nil Entry，Provider 为空）。旧路由链（mock 开关/routes/default_route/names）已移除。
func resolveStatic(sc config.ServerConfig, slot string) staticRoute {
        key := strings.ToLower(slot)
        // 1) 节点显式绑定（失效不向下继承——防意外漂移，与 Manager 同规则；落「未配置」）
        if b, ok := sc.Workflow.Nodes[key]; ok && b.ModelID != "" {
                if e, ok := entryOf(sc, b.ModelID); ok {
                        cp := e
                        return staticRoute{Provider: e.Provider, Model: e.Model, Entry: &cp}
                }
                return staticRoute{}
        }
        // 2) 全局默认（kind → 条目）：未绑定节点自动继承
        if def := sc.Workflow.Defaults[nodeKindOf(key)]; def != "" {
                if e, ok := entryOf(sc, def); ok {
                        cp := e
                        return staticRoute{Provider: e.Provider, Model: e.Model, Entry: &cp}
                }
        }
        // 3) 未配置（无旧路由链、无 mock、无默认模型）
        return staticRoute{}
}

func priceOf(mc config.ModelCfg, provider, model string) *config.LLMPrice {
        var byProvider *config.LLMPrice
        for i := range mc.Pricing {
                p := &mc.Pricing[i]
                if p.Provider != provider {
                        continue
                }
                if p.Model == model || model == "" || p.Model == "" {
                        return p
                }
                if byProvider == nil {
                        byProvider = p
                }
        }
        return byProvider
}

// voiceTrackOf 语音轨道静态解析（与 config.Manager.VoiceTracks 同规则；无 Manager 依赖）
// v3.9.1：节点显式绑定 → 全局默认（tts/asr）→ 旧语义（冲刺 server/日常 client；tts 恒 server）。
func voiceTrackOf(sc config.ServerConfig, node, sessType string) (track string, supplier string, entry *config.ModelEntry) {
        // 1) 节点显式绑定
        if b, ok := sc.Workflow.Nodes[node]; ok && b.ModelID != "" {
                if e, ok := entryOf(sc, b.ModelID); ok {
                        if e.Provider == "client_side" {
                                return "client", "", &e
                        }
                        cp := e
                        return "server", e.Provider, &cp
                }
                // 显式绑定失效：不向下继承（防意外漂移）；落旧语义
                if node == "iv_asr" && sessType == "sprint" {
                        return "server", "", nil
                }
                if node == "iv_tts" {
                        return "server", "", nil
                }
                return "client", "", nil
        }
        // 2) 全局默认（v3.9.1：asr/tts kind 默认）
        if def := sc.Workflow.Defaults[nodeKindOf(node)]; def != "" {
                if e, ok := entryOf(sc, def); ok {
                        if e.Provider == "client_side" {
                                return "client", "", &e
                        }
                        cp := e
                        return "server", e.Provider, &cp
                }
        }
        // 3) 旧语义
        if node == "iv_asr" && sessType == "sprint" {
                return "server", "", nil // 冲刺包云端声学实测卖点（未绑定时）
        }
        if node == "iv_tts" {
                return "server", "", nil // 未绑定 = 现状（服务端三件套）
        }
        return "client", "", nil // iv_asr 未绑定且非冲刺 = 日常端侧
}

// RouteView v3.9：静态路由视图（后台工作流页"当前生效"列；工作流绑定优先）。
// fromEntry=true 表示路由来自工作流绑定的模型库条目。
func RouteView(sc config.ServerConfig, slot string) (provider, model string, fromEntry bool) {
        rt := resolveStatic(sc, slot)
        return rt.Provider, rt.Model, rt.Entry != nil
}

// VoiceTrackView 语音轨道静态解析视图（admin workflow GET 下发用；与运行态 VoiceTracks 同规则）。
// 返回 (track, supplier, entry)：track=client|server；supplier 非空=绑定了具体云端供应商；entry=解析出的条目快照。
func VoiceTrackView(sc config.ServerConfig, node, sessType string) (track, supplier string, entry *config.ModelEntry) {
        return voiceTrackOf(sc, node, sessType)
}

/* ---------- 测算 ---------- */

// EstCall 单槽位测算明细（口径透明：调用数 × miss/cached/out × 单价）
type EstCall struct {
        Slot         string  `json:"slot"`
        Provider     string  `json:"provider"`
        Model        string  `json:"model"`
        Calls        int     `json:"calls"`
        MissTokens   int     `json:"miss_tokens_per_call"`
        CachedTokens int     `json:"cached_tokens_per_call"`
        OutTokens    int     `json:"out_tokens_per_call"`
        CostYuan     float64 `json:"cost_yuan"`
        Note         string  `json:"note,omitempty"`
}

// EstResult 一类业务的每场测算
type EstResult struct {
        PerSessionYuan float64   `json:"per_session_yuan"`
        Calls          []EstCall `json:"calls"`
}

// CostEstimate 按给定配置测算每场成本：标准面试 / 简历深挖 / 高品质冲刺包（LLM+云语音）。
// v3.9：语音价格按工作流节点（iv_tts/iv_asr）解析——端侧条目 = 0；云端条目 = 条目价；
// 未绑定 = 沿用 asr/tts 全局供应商核算字段（旧口径）。
func CostEstimate(sc config.ServerConfig) map[string]any {
        mc := sc.Model
        prof := profileOr(mc.CostProfile)
        estimate := func(calls []config.ProfileCall) EstResult {
                res := EstResult{Calls: []EstCall{}}
                for _, c := range calls {
                        rt := resolveStatic(sc, c.Slot)
                        ec := EstCall{
                                Slot: strings.ToUpper(c.Slot), Provider: rt.Provider, Model: rt.Model,
                                Calls: c.Calls, MissTokens: c.MissTokens, CachedTokens: c.CachedTokens, OutTokens: c.OutTokens,
                        }
                        // 价目：工作流绑定条目价优先 → model.pricing 价目表 → 0 元+警告
                        if rt.Entry == nil {
                                ec.Note = "未配置（该节点未绑定模型也未设全局默认）——按 0 元计；到后台工作流编排绑定后才有真实测算"
                        } else if rt.Entry.Pricing.InYuanPerM > 0 || rt.Entry.Pricing.OutYuanPerM > 0 {
                                per := float64(c.MissTokens)/1e6*rt.Entry.Pricing.InYuanPerM +
                                        float64(c.CachedTokens)/1e6*rt.Entry.Pricing.CacheHitYuanPerM +
                                        float64(c.OutTokens)/1e6*rt.Entry.Pricing.OutYuanPerM
                                ec.CostYuan = roundFine(per * float64(c.Calls))
                        } else {
                                if priceOf(mc, rt.Provider, rt.Model) == nil {
                                        ec.Note = "价目表缺 " + rt.Provider + "/" + rt.Model + " 条目（model.pricing）——按 0 计，请补价目"
                                } else {
                                        price := priceOf(mc, rt.Provider, rt.Model)
                                        per := float64(c.MissTokens)/1e6*price.InYuanPerM +
                                                float64(c.CachedTokens)/1e6*price.CacheHitYuanPerM +
                                                float64(c.OutTokens)/1e6*price.OutYuanPerM
                                        ec.CostYuan = roundFine(per * float64(c.Calls))
                                }
                        }
                        res.PerSessionYuan += ec.CostYuan
                        res.Calls = append(res.Calls, ec)
                }
                res.PerSessionYuan = roundFine(res.PerSessionYuan)
                return res
        }

        interview := estimate(prof.Interview)
        deepdig := estimate(prof.DeepDig)

        // 云语音轨价格：工作流节点解析（端侧=0）→ 条目价 / 未绑定走 asr/tts 全局供应商核算字段
        ttsTrack, ttsSup, ttsEntry := voiceTrackOf(sc, "iv_tts", "standard")
        asrTrack, asrSup, asrEntry := voiceTrackOf(sc, "iv_asr", "sprint")
        asrPrice, ttsPrice := 0.0, 0.0
        var trackNote string
        if asrTrack == "client" {
                trackNote = "作答转写=端侧（App 本地识别，0 元）"
        } else if asrEntry != nil {
                asrPrice = asrEntry.Pricing.ASRYuanPerHour
                trackNote = "作答转写=云端 " + asrEntry.DisplayName
        } else if p, ok := sc.ASR.Providers[sc.ASR.Supplier]; ok {
                asrPrice = p.CostYuanPerHour
                trackNote = "作答转写=云端（全局 asr.supplier=" + sc.ASR.Supplier + "）"
        }
        if ttsTrack == "client" {
                trackNote += "；出题语音=端侧（App 本地合成，0 元）"
        } else if ttsEntry != nil {
                ttsPrice = ttsEntry.Pricing.TTSYuanPerKiloChars
                trackNote += "；出题语音=云端 " + ttsEntry.DisplayName
        } else if p, ok := sc.TTS.Providers[sc.TTS.Supplier]; ok {
                ttsPrice = p.CostYuanPerKiloChars
                trackNote += "；出题语音=云端（全局 tts.supplier=" + sc.TTS.Supplier + "）"
        }
        _ = ttsSup
        _ = asrSup
        voiceCost := float64(prof.SprintVoice.ASRSeconds)/3600*asrPrice +
                float64(prof.SprintVoice.TTSChars)/1000*ttsPrice

        sprint := map[string]any{
                "llm_per_session_yuan":    interview.PerSessionYuan,
                "voice_per_session_yuan":  roundFine(voiceCost),
                "per_session_yuan":        roundFine(interview.PerSessionYuan + voiceCost),
                "asr_seconds":              prof.SprintVoice.ASRSeconds,
                "tts_chars":                prof.SprintVoice.TTSChars,
                "asr_yuan_per_hour":        asrPrice,
                "tts_yuan_per_kilo_chars":  ttsPrice,
                "voice_track":              trackNote,
                "note":                     "冲刺包 = 同面试 LLM 轨 + 云端语音轨（语音节点选「端侧」即 0 元；日常面试语音全端侧零成本）",
        }

        return map[string]any{
                "interview": interview,
                "deepdig":   deepdig,
                "sprint":    sprint,
                "profile":   prof,
                "note":      "测算口径：标准场 token 结构 × 路由（工作流绑定优先）× 价目（条目价优先）；实测账本以 llm_calls 按版本聚合为准；口径可在 model.cost_profile 覆盖",
        }
}

func roundFine(v float64) float64 {
        if v < 1 {
                return float64(int64(v*10000+0.5)) / 10000
        }
        return float64(int64(v*100+0.5)) / 100
}
