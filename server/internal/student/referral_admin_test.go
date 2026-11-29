package student

import (
	"strings"
	"testing"
)

func TestReferralReconciliation(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	for _, acc := range []string{"ref_inviter", "ref_invited"} {
		onboard(t, svc, acc)
	}
	ref, err := svc.MyReferral("ref_inviter")
	if err != nil {
		t.Fatalf("my referral: %v", err)
	}
	if _, err := svc.RedeemReferral("ref_invited", ref.Code); err != nil {
		t.Fatalf("redeem: %v", err)
	}
	rows, sum, err := svc.ListReferrals("redeemed", 50)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Redeemed != 1 || sum.Rewards != 1 {
		t.Fatalf("汇总错误: %+v", sum)
	}
	if sum.TotalAI != sum.RewardAI*2 {
		t.Fatalf("总发放 AI 应为双方各得: %+v", sum)
	}
	if len(rows) != 1 || !rows[0].RewardSent {
		t.Fatalf("对账行错误: %+v", rows)
	}
	// 匿名：不得出现原始账户 id
	for _, r := range rows {
		if strings.Contains(r.InviterAnon, "ref_inviter") || strings.Contains(r.InvitedAnon, "ref_invited") {
			t.Fatalf("对账行泄露账户 id: %+v", r)
		}
		if !strings.HasPrefix(r.InviterAnon, "stu_") || r.RewardAI <= 0 {
			t.Fatalf("匿名/奖励字段错误: %+v", r)
		}
	}
}
