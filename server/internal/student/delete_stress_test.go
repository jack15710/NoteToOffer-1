package student

// 退订/删除压测（Sprint 5）：反复「建数据 → 删全部 → 再删一次」，验证清理彻底且幂等。
import (
	"fmt"
	"testing"
)

func TestDeleteAllStress(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)

	const rounds = 15
	for i := 0; i < rounds; i++ {
		acc := fmt.Sprintf("stress_%02d", i)
		onboard(t, svc, acc)
		for j := 0; j < 5; j++ {
			if _, err := svc.CreateBrag(acc, BragRequest{Text: fmt.Sprintf("项目 %d：SQL 看板", j)}); err != nil {
				t.Fatalf("round %d brag: %v", i, err)
			}
		}
		if _, err := svc.SaveEducation(acc, EducationDetails{GPA: "3.5", RelevantCoursework: []string{"A", "B"}}); err != nil {
			t.Fatalf("round %d edu: %v", i, err)
		}
		if _, err := svc.Resolve(acc, "Data Analytics"); err != nil {
			t.Fatalf("round %d resolve: %v", i, err)
		}
		if _, err := svc.Path(acc, "Data Analytics"); err != nil {
			t.Fatalf("round %d path: %v", i, err)
		}
		if _, err := svc.CreateApplication(acc, ApplicationInput{Company: "Acme", Role: "Analyst"}); err != nil {
			t.Fatalf("round %d apply: %v", i, err)
		}
		if _, err := svc.CreateShareCard(acc, "career"); err != nil {
			t.Fatalf("round %d share: %v", i, err)
		}
		counts, err := svc.DeleteData(acc)
		if err != nil {
			t.Fatalf("round %d delete: %v", i, err)
		}
		if len(counts) == 0 {
			t.Fatalf("round %d 删除结果为空", i)
		}
		// 数据必须清空
		var brags, apps, shares int
		_ = st.DB.QueryRow(`SELECT COUNT(1) FROM work_events WHERE account_id=? AND status='active'`, acc).Scan(&brags)
		_ = st.DB.QueryRow(`SELECT COUNT(1) FROM student_applications WHERE account_id=?`, acc).Scan(&apps)
		_ = st.DB.QueryRow(`SELECT COUNT(1) FROM student_shares WHERE account_id=?`, acc).Scan(&shares)
		if brags != 0 || apps != 0 || shares != 0 {
			t.Fatalf("round %d 未清理：brags=%d apps=%d shares=%d", i, brags, apps, shares)
		}
		// 幂等：再删一次不报错
		if _, err := svc.DeleteData(acc); err != nil {
			t.Fatalf("round %d 二次删除应幂等: %v", i, err)
		}
	}
}
