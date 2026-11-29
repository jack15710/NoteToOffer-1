// prior_test.go — v3.11.0 PRD v1.5 FR-D 单测：归一化 hash / 重投三档分类 / enforcePrior 强制。
// FR-B 单测：progressCalc 进度计算（单调、封顶 97、阶段推导、模式归一化）。
package deepdig

import (
        "encoding/json"
        "testing"

        "pivotpath/server/internal/config"
        "pivotpath/server/internal/score"
)

/* ---------- 归一化与 hash ---------- */

func TestNormalizeResume(t *testing.T) {
        cases := []struct {
                in, want string
        }{
                {"hello world", "helloworld"},      // 半角空格去除
                {"全角　空格", "全角空格"},                  // U+3000
                {"ＡＢＣ１２３", "ABC123"},               // 全角字母数字
                {"！？：", "!?:"},                     // 全角标点
                {"\n\t\r 同  一  份  简  历 ", "同一份简历"}, // 排版不敏感
        }
        for _, c := range cases {
                if got := normalizeResume(c.in); got != c.want {
                        t.Errorf("normalizeResume(%q) = %q, want %q", c.in, got, c.want)
                }
        }
}

func TestResumeHashStable(t *testing.T) {
        a := "何强 · 大区销售总监\n- 带 32 人团队，年营收 1.2 亿"
        b := "何强·大区销售总监\n-  带32人团队，年营收1.2亿"      // 空格差异
        c := "何强 · 大区销售总监\n- 带 ３２ 人团队，年营收 1.2 亿" // 全角数字=同内容
        if resumeHash(a) != resumeHash(b) {
                t.Error("空白差异应同 hash")
        }
        if resumeHash(a) != resumeHash(c) {
                t.Error("全半角差异应同 hash")
        }
        d := "完全不同的简历内容，带 32 人团队"
        if resumeHash(a) == resumeHash(d) {
                t.Error("不同内容应不同 hash")
        }
}

/* ---------- enforcePrior 三档 ---------- */

func card(total float64, dims map[string]int) *score.ScoreCard {
        c := &score.ScoreCard{Total: total}
        for _, name := range score.ResumeDimNames {
                s := 20
                if v, ok := dims[name]; ok {
                        s = v
                }
                c.Dimensions = append(c.Dimensions, score.Dim{Name: name, Max: 20, Score: s})
        }
        return c
}

func TestEnforcePriorExact(t *testing.T) {
        p := &priorInfo{Class: "exact", Resume: 88, Ability: 84,
                Card: []byte(`{"resume":{"total":88,"dimensions":[{"name":"证据质量","max":20,"score":18}]},"ability":{"total":84,"dimensions":[{"name":"技能实证","max":20,"score":16}]}}`)}
        f1 := &Fire1{}
        f1.Scores.Resume, f1.Scores.Ability = 90, 82 // 模型漂移
        f1.ScoreCards.Resume = card(90, nil)
        f1.ScoreCards.Ability = card(82, nil)
        note := enforcePrior(f1, p)
        if f1.Scores.Resume != 88 || f1.Scores.Ability != 84 {
                t.Errorf("exact：应还原历史分 88/84，得 %v/%v", f1.Scores.Resume, f1.Scores.Ability)
        }
        if f1.ScoreCards.Resume.Dimensions[0].Score != 18 {
                t.Errorf("exact：应还原历史卡维度分 18，得 %v", f1.ScoreCards.Resume.Dimensions[0].Score)
        }
        if note == "" {
                t.Error("exact：应产生 trace 备注")
        }
}

func TestEnforcePriorAdditive(t *testing.T) {
        p := &priorInfo{Class: "additive", Resume: 88}
        f1 := &Fire1{}
        f1.Scores.Resume = 85 // 违反「只增不减」
        f1.ScoreCards.Resume = card(85, nil)
        enforcePrior(f1, p)
        if f1.Scores.Resume != 88 {
                t.Errorf("additive：resume 85 低于历史 88 应钳制上调，得 %v", f1.Scores.Resume)
        }
        // 高于历史：保留（新增证据加分）
        f1b := &Fire1{}
        f1b.Scores.Resume = 92
        f1b.ScoreCards.Resume = card(92, nil)
        if note := enforcePrior(f1b, p); note != "" {
                t.Error("additive：高于历史不应触发钳制备注")
        }
        if f1b.Scores.Resume != 92 {
                t.Error("additive：高于历史应保留 92")
        }
}

func TestEnforcePriorOtherNoiseBand(t *testing.T) {
        p := &priorInfo{Class: "other", Resume: 88}
        // |Δ|=1 → 噪声带取历史
        f1 := &Fire1{}
        f1.Scores.Resume = 89
        f1.ScoreCards.Resume = card(89, nil)
        enforcePrior(f1, p)
        if f1.Scores.Resume != 88 {
                t.Errorf("other：|Δ|=1 应取历史 88，得 %v", f1.Scores.Resume)
        }
        // |Δ|=5 → 有理由的变动如实保留
        f2 := &Fire1{}
        f2.Scores.Resume = 83
        f2.ScoreCards.Resume = card(83, nil)
        enforcePrior(f2, p)
        if f2.Scores.Resume != 83 {
                t.Errorf("other：|Δ|=5 超噪声带应保留 83，得 %v", f2.Scores.Resume)
        }
}

func TestPriorDisciplineNil(t *testing.T) {
        if priorDiscipline(nil) == "" {
                t.Error("无历史应注入占位说明（模板恒引用 ${prior}）")
        }
        for _, class := range []string{"exact", "additive", "other"} {
                p := &priorInfo{Class: class, Resume: 88, Ability: 84, Text: "历史全文"}
                if priorDiscipline(p) == "" {
                        t.Errorf("class=%s 应有注入文案", class)
                }
        }
}

/* ---------- progressCalc（FR-B） ---------- */

func w() config.DeepDigProgressWeights {
        // v4.0 权重：S11 段 66 + S30 段 35 + S12 段 9（resume_only）/ 20（jd_resume）+ submit 10
        return config.DeepDigProgressWeights{Submit: 10, Fingerprint: 12, Directions: 36, Gaps: 6, Draft: 12, Roundtable: 35, Scoring: 9, JDDecode: 20}
}

func TestProgressCalcResumeOnly(t *testing.T) {
        ww := w()
        // S11 流式 0 字：submit 段 + fingerprint 阶段（resume_only 总权重 120 → scale=100/120）
        p, st, idx := progressCalc(ww, "resume_only", "", 0, 12000)
        if p != 8 || st != "fingerprint" || idx != 2 {
                t.Errorf("0 字：want 8/fingerprint/2, got %d/%s/%d", p, st, idx)
        }
        // S11 半程：(10+66×0.5)×100/120 ≈ 36
        p, st, _ = progressCalc(ww, "resume_only", "", 6000, 12000)
        if p < 30 || p > 45 || st != "directions" {
                t.Errorf("半程：want ~36/directions, got %d/%s", p, st)
        }
        // S11 完成（draft 显式）：(10+66)×100/120 ≈ 63；draft 仍是第 5 阶段
        p, st, idx = progressCalc(ww, "resume_only", "draft", 12000, 12000)
        if p != 63 || st != "draft" || idx != 5 {
                t.Errorf("draft：want 63/draft/5, got %d/%s/%d", p, st, idx)
        }
        // v4.0：S30 运行中（roundtable 半程）→ 五角色阶段中段（rt_junior_interviewer，1-based 序 8）
        p, st, idx = progressCalc(ww, "resume_only", "roundtable", 4500, 9000)
        if st != "rt_junior_interviewer" || idx != 8 {
                t.Errorf("roundtable 半程：want rt_junior_interviewer/8, got %s/%d", st, idx)
        }
        if p < 70 || p > 85 {
                t.Errorf("roundtable 半程进度异常：got %d", p)
        }
        // v4.0：S30 落库（roundtable_done）→ (10+66+35)×100/120 ≈ 92；高层阶段尾
        p, st, idx = progressCalc(ww, "resume_only", "roundtable_done", 9000, 9000)
        if p != 92 || st != "rt_executive" || idx != 10 {
                t.Errorf("roundtable_done：want 92/rt_executive/10, got %d/%s/%d", p, st, idx)
        }
        // S12 运行中（scoring 段 9 权重）：(10+66+35+9×0.5)×100/120 ≈ 96.25→96
        p, st, idx = progressCalc(ww, "resume_only", "scoring", 2000, 4000)
        if p != 96 || st != "scoring" || idx != 11 {
                t.Errorf("scoring 半程：want 96/scoring/11, got %d/%s/%d", p, st, idx)
        }
        // chars 超预期：按 1 计、封顶 97
        p, _, _ = progressCalc(ww, "resume_only", "scoring", 999999, 4000)
        if p != 97 {
                t.Errorf("超预期应封顶 97，得 %d", p)
        }
}

func TestProgressCalcJdResume(t *testing.T) {
        ww := w()
        // jd_resume：总权重 131 → 归一化 scale=100/131；S11 段 = 66×100/131 ≈ 50.4
        p, st, idx := progressCalc(ww, "jd_resume", "draft", 12000, 12000)
        if st != "draft" || idx != 5 {
                t.Errorf("jd draft：want draft/5, got %s/%d", st, idx)
        }
        var jdAll float64 = (10 + 12 + 36 + 6 + 12) * 100.0 / 131.0 // jd_resume 归一化（submit 也参与缩放）
        wantDraft := int(jdAll)
        if p != wantDraft {
                t.Errorf("jd draft 归一化：want %d, got %d", wantDraft, p)
        }
        // jd_decode 是第 11 阶段（尾项——五角色评议阶段内嵌之后）
        p, st, idx = progressCalc(ww, "jd_resume", "jd_decode", 4000, 4000)
        if st != "jd_decode" || idx != 11 || p != 97 {
                t.Errorf("jd 完成：want jd_decode/11/97, got %s/%d/%d", st, idx, p)
        }
}

func TestProgressCalcMonotonic(t *testing.T) {
        ww := w()
        last := -1
        for chars := 0; chars <= 26000; chars += 500 {
                p, _, _ := progressCalc(ww, "resume_only", "", chars, 12000)
                if p < last {
                        t.Fatalf("进度倒退：%d → %d（chars=%d）", last, p, chars)
                }
                last = p
        }
        if last != 63 {
                t.Errorf("S11 段字符顶格应为 submit+S11段=63（97 只在 S12 段到达），得 %d", last)
        }
}

/* ---------- LatestState stages 形状（依赖注入最小化：仅验证 stageList/labels） ---------- */

func TestStageList(t *testing.T) {
        // v4.0：draft 与 S12 之间内嵌五角色评议阶段（§5.4：stage label = 角色头衔）
        // v5.0：尾段内嵌 s35_cards（两段产出编排段二权重段——04 §5 进度权重表增列，纯加法）
        ro := stageList("resume_only")
        if len(ro) != 12 || ro[0] != "submit" || ro[len(ro)-1] != "s35_cards" || ro[10] != "scoring" {
                t.Errorf("resume_only 阶段序异常：%v", ro)
        }
        wantMid := []string{"rt_ai_screen", "rt_hr", "rt_junior_interviewer", "rt_hiring_manager", "rt_executive"}
        for i, k := range wantMid {
                if ro[5+i] != k {
                        t.Errorf("resume_only 圆桌阶段序异常：want %s at %d, got %s", k, 5+i, ro[5+i])
                }
        }
        jd := stageList("jd_resume")
        if len(jd) != 12 || jd[len(jd)-1] != "s35_cards" || jd[10] != "jd_decode" {
                t.Errorf("jd_resume 阶段序异常：%v", jd)
        }
}

/* ---------- priorCards JSON 往返 ---------- */

func TestPriorCardsRoundtrip(t *testing.T) {
        cards := priorCards{Resume: card(88, map[string]int{"方向匹配": 18})}
        b, _ := json.Marshal(cards)
        var back priorCards
        if json.Unmarshal(b, &back) != nil || back.Resume.Total != 88 || back.Resume.Dimensions[0].Score != 18 {
                t.Error("priorCards JSON 往返失败")
        }
}
