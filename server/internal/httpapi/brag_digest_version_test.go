package httpapi

// brag_digest_version_test.go — r63：POST /api/brag/digests/{id}/save-version。
//
// 覆盖：保存成功 → resume_history 有行且行号连续；brag 会员可用（未授 standard）；
// 非 owner 404；note_ids 越界/为空 400；不产生 llm_calls、quota_ledger_entries 无新行。

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

func bragDigestVersionSetup(t *testing.T) (s *Server, db *sql.DB, ts *httptest.Server, tokA, tokB, digestID, accA string) {
	t.Helper()
	s, db, _ = testV71Server(t)
	s.routesBragDigest()

	accAO, pairA, err := s.Accounts.LoginDevice("brag-version-a", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	accBO, pairB, err := s.Accounts.LoginDevice("brag-version-b", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	// 只授 brag（不给 standard）——本需求核心是 brag 会员即可用。
	// B 也授 brag：非 owner 403 的用例必须在通过会员 gate 之后才能测到归属校验。
	for _, acct := range []string{accAO.ID, accBO.ID} {
		if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
			VALUES(?,?,'brag_monthly','payment',1,?,?)`, "ent_brag_version_"+acct, acct,
			now.Add(30*24*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
	}
	notes := []map[string]any{
		{"note_id": "n1", "title": "支付平台迁移", "summary": "主导支付迁移，失败率降到 0.5%",
			"metrics": []string{"0.5%", "2M 用户"}, "skills": []string{"Go", "SQL"}},
		{"note_id": "n2", "title": "不该被选中的材料", "summary": "未勾选",
			"metrics": []string{"隐"}},
		{"note_id": "n3", "title": "团队协作", "summary": "带 4 人小组完成迁移",
			"skills": []string{"Leadership"}},
	}
	notesJSON, _ := json.Marshal(notes)
	if _, err := db.Exec(`INSERT INTO brag_digests(id,account_id,seq,status,note_count,notes_json,overall_json,created_at,completed_at)
		VALUES(?,?,1,'done',3,?,'{}',?,?)`, "dg_brag_version", accAO.ID, string(notesJSON),
		now.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	ts = httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return s, db, ts, pairA.AccessToken, pairB.AccessToken, "dg_brag_version", accAO.ID
}

func TestBragDigestSaveVersionWritesDirectionVersion(t *testing.T) {
	s, db, ts, tokA, _, digestID, accA := bragDigestVersionSetup(t)
	if tier, err := s.Resume.Tier(accA); err != nil || tier != "brag" {
		t.Fatalf("测试账号应为 brag 会员（不要求 standard）：tier=%q err=%v", tier, err)
	}
	count := func(q string) int {
		var n int
		if err := db.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	llmBefore := count(`SELECT COUNT(*) FROM llm_calls`)
	quotaBefore := count(`SELECT COUNT(*) FROM quota_ledger_entries`)

	code, body, raw := v71JSON(t, ts, tokA, http.MethodPost, "/api/brag/digests/"+digestID+"/save-version",
		map[string]any{"note_ids": []string{"n1", "n3"}, "direction": "Backend Engineer"})
	if code != http.StatusOK {
		t.Fatalf("save-version = %d %s", code, raw)
	}
	versionID := apiString(body["version_id"])
	if !strings.HasPrefix(versionID, "ver_") {
		t.Fatalf("version_id 前缀不符: %q (%s)", versionID, raw)
	}

	var full, source, digID, position, hash, owner string
	if err := db.QueryRow(`SELECT full_text,source,dig_id,position,text_hash,account_id
		FROM resume_history WHERE id=?`, versionID).
		Scan(&full, &source, &digID, &position, &hash, &owner); err != nil {
		t.Fatalf("resume_history 未写入: %v", err)
	}
	if source != "brag_digest" || digID != "" || position != "Backend Engineer" || owner != accA {
		t.Fatalf("resume_history 元数据不符: source=%q dig=%q position=%q owner=%q", source, digID, position, owner)
	}
	wantHash := fmt.Sprintf("%x", sha256.Sum256([]byte(full)))
	if hash != wantHash {
		t.Fatalf("text_hash 未复用现有实现: got=%s want=%s", hash, wantHash)
	}

	lines := strings.Split(full, "\n")
	if lines[0] != "Selected brag materials · Backend Engineer" {
		t.Fatalf("首行标题不符: %q", lines[0])
	}
	re := regexp.MustCompile(`^\[R(\d{3})\] .+`)
	for i, line := range lines[1:] {
		m := re.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("第 %d 行不是 [Rxxx] 单元格式: %q", i+2, line)
		}
		if m[1] != fmt.Sprintf("%03d", i+1) {
			t.Fatalf("行号不连续: 第 %d 行 = R%s，期望 R%03d", i+2, m[1], i+1)
		}
	}
	if body["line_count"] != float64(len(lines)) {
		t.Fatalf("line_count=%v，实际行数=%d", body["line_count"], len(lines))
	}
	if body["chars"] != float64(len([]rune(full))) {
		t.Fatalf("chars=%v，实际字符数=%d", body["chars"], len([]rune(full)))
	}
	for _, want := range []string{"支付平台迁移", "失败率降到 0.5%", "Metrics: 0.5% · 2M 用户", "团队协作", "Leadership"} {
		if !strings.Contains(full, want) {
			t.Fatalf("聚合文本缺少 %q:\n%s", want, full)
		}
	}
	if strings.Contains(full, "不该被选中的材料") {
		t.Fatalf("未选中的 note 混进聚合文本:\n%s", full)
	}
	var saved int
	if err := db.QueryRow(`SELECT COUNT(*) FROM resume_history WHERE id=?`, versionID).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if saved != 1 {
		t.Fatalf("version 行数=%d", saved)
	}
	if after := count(`SELECT COUNT(*) FROM llm_calls`); after != llmBefore {
		t.Fatalf("save-version 不应调模型：llm_calls %d→%d", llmBefore, after)
	}
	if after := count(`SELECT COUNT(*) FROM quota_ledger_entries`); after != quotaBefore {
		t.Fatalf("save-version 不应扣权益：quota_ledger_entries %d→%d", quotaBefore, after)
	}
}

func TestBragDigestSaveVersionValidation(t *testing.T) {
	_, db, ts, tokA, tokB, digestID, _ := bragDigestVersionSetup(t)

	// 非 owner：403（接口契约）。
	code, body, raw := v71JSON(t, ts, tokB, http.MethodPost, "/api/brag/digests/"+digestID+"/save-version",
		map[string]any{"note_ids": []string{"n1"}, "direction": "Backend Engineer"})
	if code != http.StatusForbidden {
		t.Fatalf("非 owner = %d %s，期望 403", code, raw)
	}
	if body["error_code"] != CodeForbidden && body["code"] != CodeForbidden {
		t.Fatalf("非 owner error_code=%v", body)
	}

	// note_ids 越界：400。
	code, _, raw = v71JSON(t, ts, tokA, http.MethodPost, "/api/brag/digests/"+digestID+"/save-version",
		map[string]any{"note_ids": []string{"n1", "n_missing"}, "direction": "Backend Engineer"})
	if code != http.StatusBadRequest {
		t.Fatalf("越界 note_ids = %d %s，期望 400", code, raw)
	}

	// 空 note_ids：400。
	code, _, raw = v71JSON(t, ts, tokA, http.MethodPost, "/api/brag/digests/"+digestID+"/save-version",
		map[string]any{"note_ids": []string{}, "direction": "Backend Engineer"})
	if code != http.StatusBadRequest {
		t.Fatalf("空 note_ids = %d %s，期望 400", code, raw)
	}

	// 失败请求不得写版本行。
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM resume_history WHERE source='brag_digest'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("无效请求不应写 resume_history，实际 %d 行", n)
	}
}

// r63：save-version 会员口径——与 digest 创建一致，仅 brag/standard 可用；
// free（含过期降级、即使库里有历史 digest）→ 402 PAYWALL_REQUIRED，且不写版本、不扣权益。
func TestBragDigestSaveVersionRequiresBragTier(t *testing.T) {
	s, db, _ := testV71Server(t)
	s.routesBragDigest()
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	now := time.Now().UTC()
	expired := now.Add(-24 * time.Hour).Format(time.RFC3339)
	nowText := now.Format(time.RFC3339)

	newAccount := func(device string) (accID, token string) {
		acc, pair, err := s.Accounts.LoginDevice(device, "ios-test")
		if err != nil {
			t.Fatal(err)
		}
		return acc.ID, pair.AccessToken
	}
	grant := func(accID, sku, expiresAt string) {
		if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
			VALUES(?,?,?,'payment',1,?,?)`, "ent_"+accID, accID, sku, expiresAt, nowText); err != nil {
			t.Fatal(err)
		}
	}
	insertDigest := func(accID, digestID string) {
		notes, _ := json.Marshal([]map[string]any{{
			"note_id": "n1", "title": "支付平台迁移", "summary": "主导支付迁移",
			"metrics": []string{"0.5%"}, "skills": []string{"Go"},
		}})
		if _, err := db.Exec(`INSERT INTO brag_digests(id,account_id,seq,status,note_count,notes_json,overall_json,created_at,completed_at)
			VALUES(?,?,1,'done',1,?,'{}',?,?)`, digestID, accID, string(notes), nowText, nowText); err != nil {
			t.Fatal(err)
		}
	}
	save := func(token, digestID string) (int, map[string]any, []byte) {
		return v71JSON(t, ts, token, http.MethodPost, "/api/brag/digests/"+digestID+"/save-version",
			map[string]any{"note_ids": []string{"n1"}, "direction": "Backend Engineer"})
	}
	historyRows := func(accID string) int {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM resume_history WHERE account_id=?`, accID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	ledgerRows := func(accID string) int {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE account_id=?`, accID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	t.Run("free_402_no_history", func(t *testing.T) {
		accID, token := newAccount("gate-free")
		insertDigest(accID, "dg_gate_free")
		if tier, _ := s.Resume.Tier(accID); tier != "free" {
			t.Fatalf("free 账号 tier=%q", tier)
		}
		code, body, raw := save(token, "dg_gate_free")
		if code != http.StatusPaymentRequired {
			t.Fatalf("free save-version = %d %s，期望 402", code, raw)
		}
		if body["error_code"] != CodePaywallRequired && body["code"] != CodePaywallRequired {
			t.Fatalf("free error_code=%v，期望 %s", body, CodePaywallRequired)
		}
		if n := historyRows(accID); n != 0 {
			t.Fatalf("free 被拒后不得写 resume_history，实际 %d 行", n)
		}
		if n := ledgerRows(accID); n != 0 {
			t.Fatalf("free 被拒后不得产生 quota_ledger，实际 %d 行", n)
		}
	})

	t.Run("brag_200", func(t *testing.T) {
		accID, token := newAccount("gate-brag")
		grant(accID, "brag_monthly", now.Add(30*24*time.Hour).Format(time.RFC3339))
		insertDigest(accID, "dg_gate_brag")
		code, body, raw := save(token, "dg_gate_brag")
		if code != http.StatusOK {
			t.Fatalf("brag save-version = %d %s，期望 200", code, raw)
		}
		if apiString(body["version_id"]) == "" {
			t.Fatalf("brag 未返回 version_id: %s", raw)
		}
		if n := historyRows(accID); n != 1 {
			t.Fatalf("brag 应写 1 行 resume_history，实际 %d", n)
		}
	})

	t.Run("standard_200", func(t *testing.T) {
		accID, token := newAccount("gate-standard")
		grantStandard(t, db, accID)
		insertDigest(accID, "dg_gate_standard")
		code, body, raw := save(token, "dg_gate_standard")
		if code != http.StatusOK {
			t.Fatalf("standard save-version = %d %s，期望 200", code, raw)
		}
		if apiString(body["version_id"]) == "" {
			t.Fatalf("standard 未返回 version_id: %s", raw)
		}
		if n := historyRows(accID); n != 1 {
			t.Fatalf("standard 应写 1 行 resume_history，实际 %d", n)
		}
	})

	t.Run("downgraded_free_with_history_digest_402", func(t *testing.T) {
		accID, token := newAccount("gate-downgraded")
		// 过期 brag 权益 + 历史 digest：tier 已降为 free，仍必须 402。
		grant(accID, "brag_monthly", expired)
		insertDigest(accID, "dg_gate_downgraded")
		if tier, _ := s.Resume.Tier(accID); tier != "free" {
			t.Fatalf("降级账号 tier=%q，期望 free", tier)
		}
		code, body, raw := save(token, "dg_gate_downgraded")
		if code != http.StatusPaymentRequired {
			t.Fatalf("降级 free save-version = %d %s，期望 402", code, raw)
		}
		if body["error_code"] != CodePaywallRequired && body["code"] != CodePaywallRequired {
			t.Fatalf("降级 free error_code=%v", body)
		}
		if n := historyRows(accID); n != 0 {
			t.Fatalf("降级 free 不得写 resume_history，实际 %d 行", n)
		}
	})
}
