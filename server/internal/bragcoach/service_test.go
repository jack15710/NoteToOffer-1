package bragcoach

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/store"
)

type stubLLM struct {
	calls int
	vars  []map[string]string
	out   Output
	err   error
}

func (s *stubLLM) CompleteJSON(_ context.Context, _, slot string, vars map[string]string, out any) error {
	s.calls++
	s.vars = append(s.vars, vars)
	if s.err != nil {
		return s.err
	}
	if slot != Slot {
		return &Error{Code: CodeLLMFailed, HTTP: 502, Msg: "unexpected slot: " + slot}
	}
	*(out.(*Output)) = s.out
	return nil
}

func setup(t *testing.T) (*Service, *sql.DB, *stubLLM) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "coach.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	configcatalog.Seed(st.DB)
	stub := &stubLLM{out: Output{
		MetricsToTrack:     []string{"转化率从 3% 到 3.5% 的后续追踪"},
		HowToComplete:      []string{"补齐 A/B 实验的样本量"},
		CareerContribution: "证明你能独立负责增长实验",
		NextActions:        []string{"本周补实验结论"},
		EditableNote:       "我独立设计并落地了注册转化实验，把转化率从 3% 提升到 3.5%。",
	}}
	svc := New(st.DB, stub, entitlements.New(st.DB))
	svc.ModelOf = func(string) string { return "stub-model" }
	return svc, st.DB, stub
}

func addBrag(t *testing.T, db *sql.DB, acc, id, text string) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO work_events
		(id,account_id,occurred_at,captured_at,transcript_text,dedup_hash,created_at)
		VALUES(?,?,?,?,?,?,?)`, id, acc, now, now, text, "h_"+id, now); err != nil {
		t.Fatal(err)
	}
}

func versionNums(vs []Version) []int {
	out := make([]int, 0, len(vs))
	for _, v := range vs {
		out = append(out, v.Version)
	}
	return out
}

func TestAskTwiceSameNoteAndRetention(t *testing.T) {
	svc, db, _ := setup(t)
	addBrag(t, db, "acc1", "we_1", "我在支付团队做了一个结算服务，把对账失败率从 2% 降到 0.5%")
	for i := 0; i < 4; i++ {
		st, _, err := svc.Ask(context.Background(), "acc1", "we_1", "", "", "", "")
		if err != nil {
			t.Fatalf("第 %d 次 Ask 失败: %v", i+1, err)
		}
		if st.Latest == nil {
			t.Fatalf("第 %d 次 Ask 没有 latest", i+1)
		}
	}
	st, err := svc.Get("acc1", "we_1")
	if err != nil {
		t.Fatal(err)
	}
	got := versionNums(st.Versions)
	// r89 保留策略：4 次问 → 只保留最新一版（不堆历史）。
	if len(got) != 1 || got[0] != 4 {
		t.Fatalf("保留策略不符，期望 [4]（只留最新），实际 %v", got)
	}
	if st.CurrentVersion != 4 {
		t.Fatalf("current_version=%d，期望 4", st.CurrentVersion)
	}
}

func TestIdempotencyKeyDoesNotDoubleCharge(t *testing.T) {
	svc, db, _ := setup(t)
	addBrag(t, db, "acc1", "we_1", "我把注册转化率从 3% 提升到 3.5%，独立做了 A/B 实验")
	_, _, err := svc.Ask(context.Background(), "acc1", "we_1", "", "", "", "idem-1")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = svc.Ask(context.Background(), "acc1", "we_1", "", "", "", "idem-1")
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM brag_coach_versions WHERE account_id='acc1' AND source='ai'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("同 idempotency_key 应只生成 1 版，实际 %d", n)
	}
	var spend int
	if err := db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE account_id='acc1' AND kind='coach' AND reason='spend'`).Scan(&spend); err != nil {
		t.Fatal(err)
	}
	if spend != 1 {
		t.Fatalf("同 idempotency_key 应只扣 1 次，ledger spend=%d", spend)
	}
}

func TestSaveEditThenAskUsesEditedText(t *testing.T) {
	svc, db, stub := setup(t)
	addBrag(t, db, "acc1", "we_1", "我在校园活动里负责拉赞助，谈了 3 家本地商户")
	if _, _, err := svc.Ask(context.Background(), "acc1", "we_1", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	edit := "我谈下 3 家商户共 5000 元赞助，并整理了复盘。"
	st, err := svc.SaveEdit("acc1", "we_1", edit)
	if err != nil {
		t.Fatal(err)
	}
	if st.Latest == nil || st.Latest.Source != "user" || st.Latest.EditedText != edit {
		t.Fatalf("编辑版未保存为 source=user: %+v", st.Latest)
	}
	// PUT 之后再问两次，且客户端继续把「编辑框里的 user 编辑文本」作为 previous_note 传回：
	// v3、v4 的输入都应指向 v2（user），v4 之后保留 [4, 2, 1]，v3 被裁掉。
	for i := 0; i < 2; i++ {
		if _, _, err := svc.Ask(context.Background(), "acc1", "we_1", "", edit, "再补一句：这 3 家都是本地餐饮", ""); err != nil {
			t.Fatal(err)
		}
	}
	last := stub.vars[len(stub.vars)-1]
	if last["previous_note"] != edit {
		t.Fatalf("POST 未把编辑框作为 previous_note 传入：%q", last["previous_note"])
	}
	if !strings.Contains(last["user_update"], "本地餐饮") {
		t.Fatalf("POST 未传入 user_update：%q", last["user_update"])
	}
	st2, err := svc.Get("acc1", "we_1")
	if err != nil {
		t.Fatal(err)
	}
	if st2.Latest == nil || st2.Latest.Version != 4 {
		t.Fatalf("编辑后再次问应生成 v4，实际 %+v", st2.Latest)
	}
	// r89 保留策略：只留最新一版；用户编辑内容作为 previous_note 进入了新版输入（上面已断言）。
	if st2.Latest.Input.PreviousNote != edit {
		t.Fatalf("v4.input.previous_note=%q，期望保留用户编辑原文 %q", st2.Latest.Input.PreviousNote, edit)
	}
	got := versionNums(st2.Versions)
	if len(got) != 1 || got[0] != 4 {
		t.Fatalf("PUT→POST→POST 后应只保留 [4]（最新版），实际 %v", got)
	}
	if st2.Latest.Model != "stub-model" {
		t.Fatalf("版本 model 未记录：%q", st2.Latest.Model)
	}
	var in Input
	if err := json.Unmarshal([]byte(mustInputJSON(t, db, st2.Latest.ID)), &in); err != nil {
		t.Fatal(err)
	}
	if in.PreviousNote != edit {
		t.Fatalf("版本 input_json.previous_note=%q，期望编辑正文", in.PreviousNote)
	}
}

func mustInputJSON(t *testing.T, db *sql.DB, versionID string) string {
	t.Helper()
	var raw string
	if err := db.QueryRow(`SELECT input_json FROM brag_coach_versions WHERE id=?`, versionID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestFailureRefundsAndDoesNotCount(t *testing.T) {
	svc, db, stub := setup(t)
	addBrag(t, db, "acc1", "we_1", "我做了一次用户访谈，发现新用户不知道在哪里绑定邮箱")
	stub.err = context.DeadlineExceeded
	if _, _, err := svc.Ask(context.Background(), "acc1", "we_1", "", "", "", ""); err == nil {
		t.Fatal("LLM 失败应返回错误")
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM brag_coach_versions WHERE account_id='acc1'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("失败不应落版本，实际 %d", n)
	}
	var refund int
	if err := db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE account_id='acc1' AND kind='coach' AND reason='refund'`).Scan(&refund); err != nil {
		t.Fatal(err)
	}
	if refund != 1 {
		t.Fatalf("失败应退款 1 次，实际 %d", refund)
	}
	// 退款后额度未被占用：下一次成功仍应有版本。
	stub.err = nil
	if _, _, err := svc.Ask(context.Background(), "acc1", "we_1", "", "", "", ""); err != nil {
		t.Fatalf("退款后重试应成功: %v", err)
	}
}

func TestEmptyOutputRefunds(t *testing.T) {
	svc, db, stub := setup(t)
	addBrag(t, db, "acc1", "we_1", "我参加了一次行业分享会，认识了两位做增长的朋友")
	stub.out = Output{}
	_, _, err := svc.Ask(context.Background(), "acc1", "we_1", "", "", "", "")
	if err == nil {
		t.Fatal("空输出应报错")
	}
	if be, ok := AsErr(err); !ok || be.Code != CodeEmptyResult {
		t.Fatalf("应返回 EMPTY_RESULT，实际 %v", err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM brag_coach_versions WHERE account_id='acc1'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("空输出不应落版本，实际 %d", n)
	}
}

func TestBackfillLegacyCardAndLegacyView(t *testing.T) {
	svc, db, _ := setup(t)
	addBrag(t, db, "acc1", "we_1", "我整理了团队的周报模板，减少了重复沟通")
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO notes_coach_cards(note_id,account_id,attention,approach,evidence_json,done_flags,created_at)
		VALUES('we_1','acc1','注意量化','先补一个数字','["补数字"]','{}',?)`, now); err != nil {
		t.Fatal(err)
	}
	n, err := svc.Backfill()
	if err != nil || n != 1 {
		t.Fatalf("Backfill n=%d err=%v", n, err)
	}
	// 幂等：再跑一次不重复。
	if n2, err := svc.Backfill(); err != nil || n2 != 0 {
		t.Fatalf("Backfill 第二次应 0，实际 n=%d err=%v", n2, err)
	}
	st, err := svc.Get("acc1", "we_1")
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Versions) != 1 || st.Versions[0].Source != "legacy" {
		t.Fatalf("legacy 回填不符: %+v", st.Versions)
	}
	card, err := svc.LegacyCard("acc1", "we_1")
	if err != nil || card == nil {
		t.Fatalf("LegacyCard err=%v card=%v", err, card)
	}
	if card["attention"] != "注意量化" {
		t.Fatalf("LegacyCard attention=%v", card["attention"])
	}
}

func TestOwnershipMismatch(t *testing.T) {
	svc, db, _ := setup(t)
	addBrag(t, db, "acc1", "we_1", "我负责的项目上线后，客服工单下降了 20%")
	if _, _, err := svc.Ask(context.Background(), "acc2", "we_1", "", "", "", ""); err == nil {
		t.Fatal("别人的 brag 不应可问")
	} else if be, ok := AsErr(err); !ok || be.Code != CodeNotFound {
		t.Fatalf("应返回 NOT_FOUND，实际 %v", err)
	}
}
