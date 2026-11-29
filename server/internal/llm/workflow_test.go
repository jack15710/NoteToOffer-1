// workflow_test.go — v3.9.13 工作流编排回归：
//  1. 节点显式绑定 → 条目路由（绑定即用户意图）；
//  2. 全局默认（workflow.defaults）应用到未绑定节点；
//  3. 未绑定且无全局默认 → 硬报错（无默认模型、无回退）；
//  4. 绑定失效（条目不存在）→ 报错，不向下继承（防意外漂移）；
//  5. 语音节点：端侧条目 → track=client（App 本地，0 元）；云端条目 → track=server + 供应商直调；
//  6. CostEstimate：绑定条目按条目价计；未配置节点 0 元+「未配置」注记；语音端侧 = 0 元。
package llm

import (
        "net/http"
        "testing"

        "pivotpath/server/internal/config"
)

// wfManager 构造带 workflow 的测试 Manager（复用 testManager 网关脚手架）
func wfManager(t *testing.T, mutate func(map[string]any)) (*Manager, *config.ServerConfig) {
        t.Helper()
        m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {}, func(cfg map[string]any) {
                if mutate != nil {
                        mutate(cfg)
                }
        })
        sc := m.cfg.Server()
        return m, sc
}

func TestWorkflowNodeBinding(t *testing.T) {
        m, _ := wfManager(t, func(cfg map[string]any) {
                // 只给 s11 绑定真实条目（显式绑定即用户意图）
                cfg["workflow"] = map[string]any{
                        "nodes": map[string]any{
                                "s11": map[string]any{"model_id": "zhipu-glm-5-3"},
                        },
                }
        })
        rt, err := m.resolveRoute("S11")
        if err != nil {
                t.Fatalf("显式绑定应解析成功: %v", err)
        }
        if rt.Provider != "zhipu" || rt.Model != "glm-5.3" {
                t.Fatalf("节点显式绑定应路由到条目: got %s/%s", rt.Provider, rt.Model)
        }
        // 未绑定节点（无全局默认）→ 硬报错（v3.9.13：不再落旧路由链）
        if _, err := m.resolveRoute("S22"); err == nil {
                t.Fatal("未绑定且无全局默认应硬报错（无默认模型）")
        }
}

func TestWorkflowGlobalDefault(t *testing.T) {
        m, _ := wfManager(t, func(cfg map[string]any) {
                cfg["workflow"] = map[string]any{
                        "defaults": map[string]any{"llm": "deepseek-chat"},
                }
        })
        // 未绑定的 llm 节点自动继承全局默认
        rt, err := m.resolveRoute("S14")
        if err != nil {
                t.Fatalf("全局默认应生效: %v", err)
        }
        if rt.Provider != "deepseek" || rt.Model != "deepseek-chat" {
                t.Fatalf("未绑定节点应继承全局默认 deepseek-chat: got %s/%s", rt.Provider, rt.Model)
        }
        // 节点显式绑定仍优先于全局默认
        m2, _ := wfManager(t, func(cfg map[string]any) {
                cfg["workflow"] = map[string]any{
                        "defaults": map[string]any{"llm": "deepseek-chat"},
                        "nodes":   map[string]any{"s11": map[string]any{"model_id": "zhipu-glm-5-3-flash"}},
                }
        })
        rt2, err2 := m2.resolveRoute("S11")
        if err2 != nil || rt2.Provider != "zhipu" || rt2.Model != "glm-5.3-flash" {
                t.Fatalf("显式绑定应压过全局默认: %v %s/%s", err2, rt2.Provider, rt2.Model)
        }
}

func TestWorkflowUnconfiguredHardError(t *testing.T) {
        // v3.9.13 红线：完全未配置 → 所有 llm 节点硬报错（绝不静默走任何默认模型）
        m, _ := wfManager(t, func(cfg map[string]any) {
                cfg["workflow"] = map[string]any{}
        })
        for _, slot := range []string{"S11", "S12", "S14", "S22", "S25"} {
                if _, err := m.resolveRoute(slot); err == nil {
                        t.Fatalf("未配置节点 %s 必须硬报错（无默认模型 / 无回退）", slot)
                }
        }
}

func TestWorkflowBrokenBindingNoInherit(t *testing.T) {
        m, _ := wfManager(t, func(cfg map[string]any) {
                cfg["workflow"] = map[string]any{
                        "defaults": map[string]any{"llm": "zhipu-glm-5-3"},
                        "nodes":   map[string]any{"s12": map[string]any{"model_id": "no-such-entry"}},
                }
        })
        // 绑定失效：硬报错——不向下继承全局默认（防意外漂移），也不落旧路由链
        if _, err := m.resolveRoute("S12"); err == nil {
                t.Fatal("绑定失效应硬报错（不向下继承全局默认）")
        }
}

func TestWorkflowVoiceTracks(t *testing.T) {
        // ① iv_tts 绑端侧 → client；② iv_asr 绑云端 → server+供应商
        m, _ := wfManager(t, func(cfg map[string]any) {
                cfg["workflow"] = map[string]any{
                        "nodes": map[string]any{
                                "iv_tts": map[string]any{"model_id": "tts-client"},
                                "iv_asr": map[string]any{"model_id": "asr-tencent"},
                        },
                }
        })
        ttsTrack, ttsSup, _, _ := m.cfg.VoiceTracks("standard")
        if ttsTrack != "client" || ttsSup != "" {
                t.Fatalf("iv_tts 绑端侧应 client: got %s/%s", ttsTrack, ttsSup)
        }
        _, _, asrTrack, asrSup := m.cfg.VoiceTracks("standard")
        if asrTrack != "server" || asrSup != "tencent" {
                t.Fatalf("iv_asr 绑腾讯云应 server+tencent: got %s/%s", asrTrack, asrSup)
        }
        // ② 全局默认 asr=端侧：未绑定 → 日常场 client（冲刺场语义保留 server）
        m2, _ := wfManager(t, func(cfg map[string]any) {
                cfg["workflow"] = map[string]any{
                        "defaults": map[string]any{"asr": "asr-client"},
                }
        })
        if _, _, tr, _ := m2.cfg.VoiceTracks("standard"); tr != "client" {
                t.Fatalf("全局默认端侧应对日常场作答轨生效: %s", tr)
        }
        if _, _, tr, _ := m2.cfg.VoiceTracks("sprint"); tr != "client" {
                t.Fatalf("全局默认对冲刺场同样生效（用户意图优先于卖点默认）: %s", tr)
        }
}

func TestCostEstimateWorkflow(t *testing.T) {
        _, sc0 := wfManager(t, func(cfg map[string]any) {
                cfg["workflow"] = map[string]any{
                        "defaults": map[string]any{"llm": "zhipu-glm-5-3", "asr": "asr-client", "tts": "tts-client"},
                }
        })
        sc := *sc0
        out := CostEstimate(sc)
        iv, _ := out["interview"].(EstResult)
        if iv.PerSessionYuan <= 0 {
                t.Fatalf("绑定 GLM-5.3 后面试每场应按条目价测算 >0: %+v", iv)
        }
        for _, c := range iv.Calls {
                if c.Provider != "zhipu" || c.Model != "glm-5.3" {
                        t.Fatalf("测算条目应按全局默认 GLM-5.3: %+v", c)
                }
        }
        sp, _ := out["sprint"].(map[string]any)
        if sp["voice_per_session_yuan"].(float64) != 0 {
                t.Fatalf("语音节点选端侧 → 冲刺语音成本应 0: %+v", sp)
        }
        // 深挖条目价核算抽查：6000 miss + 6000 out @ 8/28 元
        dd, _ := out["deepdig"].(EstResult)
        want := 6000.0/1e6*8 + 6000.0/1e6*28 // S11
        got := 0.0
        for _, c := range dd.Calls {
                if c.Slot == "S11" {
                        got = c.CostYuan
                }
        }
        if diff := got - want; diff > 0.01 || diff < -0.01 {
                t.Fatalf("S11 条目价测算不符: got %v want %v", got, want)
        }
}

func TestCostEstimateUnconfiguredZeroWithNote(t *testing.T) {
        // v3.9.13：未配置节点 → 0 元 + 「未配置」注记（绝不隐式套默认模型）
        _, sc0 := wfManager(t, func(cfg map[string]any) {
                cfg["workflow"] = map[string]any{}
        })
        sc := *sc0
        out := CostEstimate(sc)
        iv, _ := out["interview"].(EstResult)
        if iv.PerSessionYuan != 0 {
                t.Fatalf("未配置节点应按 0 元计: %+v", iv)
        }
        if len(iv.Calls) == 0 {
                t.Fatal("测算明细仍应下发（口径透明）")
        }
        for _, c := range iv.Calls {
                if c.Provider != "" || c.Model != "" {
                        t.Fatalf("未配置节点不应出现隐式模型: %+v", c)
                }
                if c.Note == "" {
                        t.Fatalf("未配置节点应带「未配置」注记: %+v", c)
                }
        }
}

func TestWorkflowEffectiveView(t *testing.T) {
        _, sc0 := wfManager(t, func(cfg map[string]any) {
                cfg["workflow"] = map[string]any{
                        "defaults": map[string]any{"llm": "deepseek-chat"},
                        "nodes":   map[string]any{"s11": map[string]any{"model_id": "zhipu-glm-5-3"}},
                }
        })
        sc := *sc0
        if p, md, from := RouteView(sc, "S11"); p != "zhipu" || md != "glm-5.3" || from != true {
                t.Fatalf("s11 显式绑定视图: %s/%s from=%v", p, md, from)
        }
        if p, _, _ := RouteView(sc, "S12"); p != "deepseek" {
                t.Fatalf("s12 应继承全局默认 deepseek: %s", p)
        }
        // 未配置视图：provider 为空（后台红条可见）
        sc2 := *func() *config.ServerConfig {
                m, s := wfManager(t, func(cfg map[string]any) { cfg["workflow"] = map[string]any{} })
                _ = m
                return s
        }()
        if p, _, from := RouteView(sc2, "S22"); p != "" || from != false {
                t.Fatalf("未配置节点视图应为空: %s from=%v", p, from)
        }
}
