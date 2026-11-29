package resume

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

// r63c（审查 P2-9）：读回路径必须按业务传 required 键，否则 jsonout 在 required=nil
// 时按「键数量」打分，同一份畸形 P1Output 会选到与写入时不同的根对象（示例对象盖住正文）。
const decoyMultiObjectP1 = `示例：{"note":"preview","panel":["example"],"a":1,"b":2,"c":3,"d":4,"e":5} ` +
	`正式结果：{"schema_version":"4.3","panel":[{"expert_id":"REAL"}],"synthesis":{"overall_recommendation":"real"}}`

func firstPanelID(v any) string {
	for _, p := range arr(v) {
		if id := str(strMap(p)["expert_id"]); id != "" {
			return id
		}
	}
	return ""
}

func TestReviewReadbackUsesRequiredKeys(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "readback.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db := st.DB
	now := time.Now().UTC().Format(time.RFC3339)
	must := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("exec: %v", err)
		}
	}
	must(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_rb','rb@t.local',?,?)`, now, now)
	must(`INSERT INTO resume_snapshots(id,account_id,source_history_id,cleaned_text,units_json,created_at)
		VALUES('snap_rb','acc_rb','','cleaned','[]',?)`, now)
	must(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,company_name,jd_hash,kind,units_json,p1_output,derived_json,score_json,status,prompt_version,created_at)
		VALUES('rv_rb','acc_rb','snap_rb','hash','professional','Backend Engineer','Acme','jd','full','[]',?,'{}','{}','done','4.3',?)`,
		decoyMultiObjectP1, now)
	svc := New(db, nil, nil, "")

	// 写入时（P1 落库前）用的就是 requiredP1Keys；读回必须选出同一个根对象。
	write, wrep, werr := parseJSONObjectDetailed(decoyMultiObjectP1, requiredP1Keys)
	if werr != nil {
		t.Fatalf("写入侧解析失败: %v", werr)
	}
	if got := firstPanelID(write["panel"]); got != "REAL" {
		t.Fatalf("写入侧应选中正文 panel，实际 %q", got)
	}
	if wrep.Level != "strict" {
		t.Fatalf("写入侧解析级别=%s", wrep.Level)
	}

	got, err := svc.ReviewPublic("acc_rb", "rv_rb")
	if err != nil {
		t.Fatalf("ReviewPublic: %v", err)
	}
	readID := firstPanelID(got["panel"])
	if readID != "REAL" || readID != firstPanelID(write["panel"]) {
		t.Fatalf("读回 panel=%q 与写入=%q 不一致（required=nil 的旧读回会选中示例 panel）", readID, firstPanelID(write["panel"]))
	}
	if !strings.Contains(strings.ToLower(readID), "real") {
		t.Fatalf("读回 panel 不是正文对象: %q", readID)
	}
}
