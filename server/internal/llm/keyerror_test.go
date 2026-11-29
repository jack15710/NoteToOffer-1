package llm

import (
	"strings"
	"testing"

	"pivotpath/server/internal/config"
)

// v9.15.3 回归：Key 被粘到「环境变量」栏时，错误信息绝不能回显该值（真实事故）。
func TestMissingKeyErrNeverEchoesSecret(t *testing.T) {
	secret := "sk-live-TESTONLY0000000000000000.deadbeef0000000000000000000000"
	err := missingKeyErr("zhipu", &config.ModelEndpoint{APIKeyEnv: secret})
	if err == nil {
		t.Fatal("应有错误")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("错误信息回显了密钥：%v", err)
	}
	if !strings.Contains(err.Error(), "环境变量") {
		t.Fatalf("应给出可操作提示：%v", err)
	}
	// 合法变量名仍要回显（方便排障），且不回显任何密钥
	good := missingKeyErr("zhipu", &config.ModelEndpoint{APIKeyEnv: "ZHIPU_API_KEY"})
	if !strings.Contains(good.Error(), "ZHIPU_API_KEY") {
		t.Fatalf("合法变量名应回显：%v", good)
	}
	if strings.Contains(good.Error(), secret) {
		t.Fatalf("不应含密钥：%v", good)
	}
}
