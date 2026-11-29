package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestTimelineCapturePrefersLatestCoachText(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "timeline-coach.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('a1','a1@local',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	// note 1：有教练版 → 标题用最新 edited_text，sub=教练笔记。
	if _, err := st.DB.Exec(`INSERT INTO work_events(id,account_id,occurred_at,captured_at,transcript_text,organized_json,dedup_hash,created_at)
		VALUES('we_1','a1',?,?,?,'{"summary":"旧整理摘要"}','h1',?)`, now, now, "原始随记正文", now); err != nil {
		t.Fatal(err)
	}
	for i, txt := range []string{"旧教练版本", "最新教练版本：主导了支付迁移"} {
		if _, err := st.DB.Exec(`INSERT INTO brag_coach_versions(id,thread_id,account_id,note_id,version,source,edited_text,status,created_at)
			VALUES(?,?,?,?,?,'ai',?,'done',?)`, "bcv_"+string(rune('1'+i)), "th_1", "a1", "we_1", i+1, txt,
			time.Now().UTC().Add(time.Duration(i)*time.Minute).Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
	}
	// note 2：无教练版 → 回退 organized_json.summary。
	if _, err := st.DB.Exec(`INSERT INTO work_events(id,account_id,occurred_at,captured_at,transcript_text,organized_json,dedup_hash,created_at)
		VALUES('we_2','a1',?,?,?,'{"summary":"无教练整理摘要"}','h2',?)`, now, now, "第二条原文", now); err != nil {
		t.Fatal(err)
	}
	evs, _, err := st.TimelinePage("a1", "2099-01-01T00:00:00Z", "zzz", 10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]TimelineEvent{}
	for _, e := range evs {
		if e.Kind == "capture" {
			got[e.ID] = e
		}
	}
	// r94（用户口径）：列表永远显示原文；教练内容只在 Ava 教练页里看，sub 仍标记是否问过教练。
	if got["we_1"].Title != "原始随记正文" || got["we_1"].Sub != "教练笔记" {
		t.Fatalf("we_1 capture=%+v", got["we_1"])
	}
	if got["we_2"].Title != "第二条原文" {
		t.Fatalf("we_2 fallback=%+v", got["we_2"])
	}
}
