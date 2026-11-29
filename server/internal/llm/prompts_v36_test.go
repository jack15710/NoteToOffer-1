package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"pivotpath/server/internal/config"
)

/* ---------- v3.6 提示词资产库（src-ref 迁移） ---------- */

// TestPromptLibrarySlotsLoad 资产库全量装载：5 个业务槽位 + 10 个迁移槽位（含 REPAIR）
func TestPromptLibrarySlotsLoad(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {}, nil)
	want := []string{
		"S11", "S12", "S14", "S22", "S25", // 业务槽位
		"S13", "S15", "S16", "S17", "S18", "S19", "S20", "S21", "S26", // 迁移资产库
		"REPAIR", // 修复模式（修复二发已接线）
	}
	for _, slot := range want {
		if m.cfg.Slot(slot) == nil {
			t.Errorf("槽位 %s 未装载（prompts/ 目录缺文件或 JSON 不合法）", slot)
		}
	}
	// 修复 s14 丢引用 bug：persona_interviewer 片段必须存在
	if m.cfg.Fragment("persona_interviewer") == nil {
		t.Error("L1 片段 persona_interviewer 缺失（s14 引用被静默丢弃的存量 bug）")
	}
	for _, frag := range []string{"evidence_quote_gate", "dimension_rubric", "salary_est_discipline", "reconciliation_rubric", "job_keyword_rules"} {
		if m.cfg.Fragment(frag) == nil {
			t.Errorf("L1 纪律片段 %s 缺失", frag)
		}
	}
}

// TestS11V2DisciplineInPrefix S11 v3：纪律片段与自检段进前缀（字节级稳定 → 缓存命中区），
// 尾部只留任务正文（动态简历注入）——缓存纪律不回退。
func TestS11V2DisciplineInPrefix(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {}, nil)
	sl := m.cfg.Slot("S11")
	if sl == nil {
		t.Fatal("S11 未装载")
	}
	if sl.Version < 3 {
		t.Fatalf("S11 应为 v3（v5.2 合并版），实际 v%d", sl.Version)
	}
	p, tail := AssembleSplit(sl, m.cfg, map[string]string{"manifest": "候选人简历正文", "profile": "", "tier": "mid", "intent": "", "jd": "", "prior_scores": ""})
	if !strings.Contains(p+tail, "候选人简历正文") {
		t.Error("装配后应注入简历正文")
	}
	if !strings.Contains(p+tail, "seats") {
		t.Error("S11 v3 应包含 seats 输出契约")
	}
}

// TestS16S17Assemble 迁移槽位装配冒烟：变量注入 + 纪律片段引用展开
func TestS16S17Assemble(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {}, nil)
	for _, c := range []struct {
		slot    string
		vars    map[string]string
		mustHit []string
	}{
		{"S16", map[string]string{"resume_text": "张三的简历原文"}, []string{"简历诊断师", "张三的简历原文", "逐字", "potential_score"}},
		{"S17", map[string]string{"resume_text": "简历", "jd_text": "JD"}, []string{"面试官大概率会问", "answer_outline", "evidence_hint"}},
		{"S26", map[string]string{"direction_json": "{}", "user_materials": "素材"}, []string{"投递去向", "orgs", "绝不编造单位名"}},
	} {
		sl := m.cfg.Slot(c.slot)
		if sl == nil {
			t.Fatalf("%s 未装载", c.slot)
		}
		full := Assemble(sl, m.cfg, c.vars)
		for _, kw := range c.mustHit {
			if !strings.Contains(full, kw) {
				t.Errorf("%s 装配产物缺关键词 %q", c.slot, kw)
			}
		}
	}
}

// TestRepairDirectiveFromSlot r61：修复二发指令按槽位语言选 REPAIR_ZH / REPAIR_EN（REPAIR 兜底）。
func TestRepairDirectiveFromSlot(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {}, nil)

	// 中文槽位 → 中文修复指令
	zh := m.repairDirective(failInfo{Text: "{\"ok\":true  ← 半截", Err: "unexpected end of JSON input"}, "P1_REVIEW_ZH")
	for _, kw := range []string{"修复模式", "unexpected end of JSON input", "{\"ok\":true  ← 半截", "只输出 JSON 本体", "使用中文"} {
		if !strings.Contains(zh, kw) {
			t.Errorf("REPAIR_ZH 修复指令缺关键词 %q，实际 %q", kw, zh)
		}
	}

	// 英文槽位 → 英文修复指令（不能再用中文指令把英文输出带偏）
	en := m.repairDirective(failInfo{Text: "{\"ok\":true  ← cut", Err: "unexpected end of JSON input"}, "P1_REVIEW_EN")
	for _, kw := range []string{"Repair mode", "unexpected end of JSON input", "{\"ok\":true  ← cut", "JSON body only", "English"} {
		if !strings.Contains(en, kw) {
			t.Errorf("REPAIR_EN 修复指令缺关键词 %q，实际 %q", kw, en)
		}
	}
	for _, bad := range []string{"修复模式", "使用中文", "输出必须是单个合法 JSON 对象"} {
		if strings.Contains(en, bad) {
			t.Errorf("英文槽位不应拿到中文指令：%q", bad)
		}
	}

	// 语言中立槽位 → 回退 REPAIR（兼容旧库）
	mid := m.repairDirective(failInfo{Err: "boom"}, "S22")
	if !strings.Contains(mid, "修复模式") {
		t.Errorf("语言中立槽位应回退 REPAIR，实际 %q", mid)
	}

	// 槽位整体删除 → 内置兜底（英文槽位给英文兜底，绝不让修复路径阻塞）
	empty := &Manager{}
	if fb := empty.repairDirective(failInfo{}, "P2_REWRITE_EN"); !strings.Contains(fb, "Repair directive") {
		t.Fatalf("空 Manager + 英文槽位应回退英文指令，实际 %q", fb)
	}
	if fb := empty.repairDirective(failInfo{}, "P2_REWRITE_ZH"); !strings.Contains(fb, "修复指令") {
		t.Fatalf("空 Manager + 中文槽位应回退中文指令，实际 %q", fb)
	}
}

// TestRepairDirectiveUsesSlotLanguageAttribute r62（P2-7）：修复指令优先按槽位 Language 属性选
// REPAIR_EN/REPAIR_ZH，只有属性为空时才退回 _EN/_ZH 后缀。
// 用例用没有 _EN 后缀、但 language=en 的探针槽位，证明判定不再只靠后缀。
func TestRepairDirectiveUsesSlotLanguageAttribute(t *testing.T) {
	tmp := t.TempDir()
	src := "../../config"
	for _, f := range []string{"server.json", "public.json"} {
		b, err := os.ReadFile(filepath.Join(src, f))
		if err != nil {
			t.Fatalf("读 %s: %v", f, err)
		}
		if err := os.WriteFile(filepath.Join(tmp, f), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(tmp, "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"l1.json", "repair_en.json"} {
		b, err := os.ReadFile(filepath.Join(src, "prompts", f))
		if err != nil {
			t.Fatalf("读 prompts/%s: %v", f, err)
		}
		if err := os.WriteFile(filepath.Join(tmp, "prompts", f), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	probe := `{"slot_id":"REPAIR_LANG_PROBE","version":1,"status":"active","language":"en",` +
		`"sections":[{"section_id":"task","body":"Original task."}]}`
	if err := os.WriteFile(filepath.Join(tmp, "prompts", "repair_lang_probe.json"), []byte(probe), 0o644); err != nil {
		t.Fatal(err)
	}
	cm, err := config.New(tmp)
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	m := &Manager{cfg: cm}

	dir := m.repairDirective(failInfo{Err: "boom"}, "REPAIR_LANG_PROBE")
	for _, kw := range []string{"Repair mode", "English"} {
		if !strings.Contains(dir, kw) {
			t.Errorf("Language=en 的槽位应选 REPAIR_EN（缺关键词 %q），实际 %q", kw, dir)
		}
	}
	for _, bad := range []string{"修复模式", "使用中文"} {
		if strings.Contains(dir, bad) {
			t.Errorf("Language=en 的槽位不应拿到中文修复指令：%q", bad)
		}
	}
}

// TestS51LanguagePromptSlots r63：方向卡多语言槽位装载/装配（S51_EN/S51_ZH + 语言中立 S51 兜底）。
func TestS51LanguagePromptSlots(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {}, nil)
	for _, tc := range []struct {
		slot, lang, mustHit string
	}{
		{"S51_EN", "en", "Direction-matching specialist"},
		{"S51_ZH", "zh", "方向匹配师"},
	} {
		sl := m.cfg.Slot(tc.slot)
		if sl == nil {
			t.Fatalf("%s 未装载", tc.slot)
		}
		if sl.Language != tc.lang {
			t.Errorf("%s language=%q，期望 %q", tc.slot, sl.Language, tc.lang)
		}
		full := Assemble(sl, m.cfg, map[string]string{
			"mode": "initial_match", "resume_text": "Sample resume", "user_direction": "",
		})
		for _, kw := range []string{tc.mustHit, "3-4", "initial_match", "evidence", "gaps", "typical_roles"} {
			if !strings.Contains(full, kw) {
				t.Errorf("%s 装配产物缺关键词 %q", tc.slot, kw)
			}
		}
		if strings.Contains(full, "${") {
			t.Errorf("%s 装配后仍有未替换变量: %q", tc.slot, full)
		}
	}
	if sl := m.cfg.Slot("S51"); sl == nil || sl.Language != "" {
		t.Fatal("S51 语言中立兜底槽位应保留且无 Language 属性")
	}
}

func TestRepairSecondShotUsesRepairSlot(t *testing.T) {
	var hits int32
	var secondBody string
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if atomic.AddInt32(&hits, 1) == 2 {
			secondBody = string(body)
		}
		if atomic.LoadInt32(&hits) == 1 {
			_ = json.NewEncoder(w).Encode(okBody(`这不是 JSON 而是一段散文`))
			return
		}
		_ = json.NewEncoder(w).Encode(okBody(`{"total_score":60,"sub_scores":{"completeness":60,"evidence":55,"targeting":50,"expression":65,"formatting":70},"issues":[],"direction_advice":"ok","potential_score":72}`))
	}, nil)
	m.SetDataDir(t.TempDir())
	var out map[string]any
	if err := m.CompleteJSON(context.Background(), "", "S16", map[string]string{"resume_text": "简历原文"}, &out); err != nil {
		t.Fatalf("修复二发后应成功: %v", err)
	}
	if hits != 2 {
		t.Fatalf("期望 2 次调用（坏 JSON → 修复二发），实际 %d", hits)
	}
	for _, kw := range []string{"修复模式", "这不是 JSON 而是一段散文"} {
		if !strings.Contains(secondBody, kw) {
			t.Errorf("修复二发请求体缺 REPAIR 关键内容 %q", kw)
		}
	}
}

// TestPromptFilesNoMojibake 全部提示词文件无 U+FFFD 替换符（乱码=提示词资产损坏）
func TestPromptFilesNoMojibake(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {}, nil)
	_ = m
	for _, slot := range []string{"S11", "S12", "S13", "S14", "S15", "S16", "S17", "S18", "S19", "S20", "S21", "S22", "S25", "S26", "REPAIR"} {
		sl := m.cfg.Slot(slot)
		if sl == nil {
			continue
		}
		for _, sec := range sl.Sections {
			if strings.ContainsRune(sec.Body, '\uFFFD') {
				t.Errorf("槽位 %s 段 %s 正文含乱码替换符", slot, sec.SectionID)
			}
		}
	}
	for id, f := range m.cfg.Fragments() {
		if strings.ContainsRune(f.Body, '\uFFFD') {
			t.Errorf("L1 片段 %s 正文含乱码替换符", id)
		}
	}
}

var _ = httptest.NewServer // 保持 import（脚手架引用）

// TestCondenseLanguagePromptSlots r68：压缩兜底槽位装载/装配（中英各一）。
func TestCondenseLanguagePromptSlots(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {}, nil)
	for _, tc := range []struct{ slot, lang, mustHit string }{
		{"CONDENSE_EN", "en", "Resume condensation editor"},
		{"CONDENSE_ZH", "zh", "简历压缩编辑"},
	} {
		sl := m.cfg.Slot(tc.slot)
		if sl == nil {
			t.Fatalf("%s 未装载", tc.slot)
		}
		if sl.Language != tc.lang {
			t.Errorf("%s language=%q，期望 %q", tc.slot, sl.Language, tc.lang)
		}
		full := Assemble(sl, m.cfg, map[string]string{
			"RESUME_JSON": `{"resume":{"sections":[]}}`, "TARGET_PAGES": "1",
			"REDUCE_RATIO": "35%", "WRITING_GUIDANCE": "shrink duplicates",
		})
		for _, kw := range []string{tc.mustHit, "35%", "shrink duplicates", "resume"} {
			if !strings.Contains(full, kw) {
				t.Errorf("%s 装配产物缺关键词 %q", tc.slot, kw)
			}
		}
		if strings.Contains(full, "${") {
			t.Errorf("%s 装配后仍有未替换变量", tc.slot)
		}
	}
}
