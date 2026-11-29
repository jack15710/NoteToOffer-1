package interview

import (
	"path/filepath"
	"testing"

	"pivotpath/server/internal/store"
)

// v5.0.4：方向来源必须走 direction_cards.deep_dig_id（历史列名）+ resume_history.position。
func TestResumeDirectionUsesDeepDigColumn(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('a1','a1@test','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO deep_digs(id,account_id,mode,state,resume_text,jd_text,intent,resume_hash,created_at,updated_at) VALUES('dig1','a1','resume_only','reported','r','','','h','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO direction_cards(id,account_id,deep_dig_id,rank,title,created_at) VALUES('dc1','a1','dig1',1,'AI 产品总监','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,full_text,text_hash,created_at) VALUES('ver1','a1','dig1','original','r','h','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	s := &Service{DB: st.DB}
	if _, pos := s.resumeDirectionByID("a1", "ver1"); pos != "AI 产品总监" {
		t.Fatalf("方向应来自 direction_cards.deep_dig_id，实得 %q", pos)
	}
	// 版本岗位快照优先
	if _, err := st.DB.Exec(`UPDATE resume_history SET position='数据产品经理' WHERE id='ver1'`); err != nil {
		t.Fatal(err)
	}
	if _, pos := s.resumeDirectionByID("a1", "ver1"); pos != "数据产品经理" {
		t.Fatalf("版本 position 快照应优先，实得 %q", pos)
	}
}
