package resume

// budget.go — P1/P2 模型预算热读（r11）。
//
// 口径：CompleteText 的 max_tokens 不再写死 80000，统一从 config_items 读取：
//   - 输出预算：model.p1_budget_out / model.p2_budget_out（max_tokens）
//   - 输入硬上限：model.p1_budget_in / model.p2_budget_in（按 4 字符/token 估算，超限截断并打标记）
//
// 每次调用前实时读库（cfgval），后台改完下一次调用即生效，无需重启。

import (
	"fmt"
	"log"

	"pivotpath/server/internal/cfgval"
)

const (
	budgetMin = 1000
	budgetMax = 300000 // 输出预算硬上限（r46a：DeepSeek 输出 384k，默认 300k；防误配）
)

func clampBudget(n, def int) int {
	if n <= 0 {
		n = def
	}
	if n < budgetMin {
		n = budgetMin
	}
	if n > budgetMax {
		n = budgetMax
	}
	return n
}

// p1BudgetOut P1 输出 max_tokens（model.p1_budget_out，默认 300000）。
func (s *Service) p1BudgetOut() int {
	return clampBudget(cfgval.IntCat(s.DB, "model.p1_budget_out", 300000), 300000)
}

// p1BudgetIn P1 输入硬上限 token（model.p1_budget_in，默认 100000）。
func (s *Service) p1BudgetIn() int {
	return clampBudget(cfgval.IntCat(s.DB, "model.p1_budget_in", 100000), 100000)
}

// p2BudgetOut P2 输出 max_tokens（model.p2_budget_out，默认 300000）。
func (s *Service) p2BudgetOut() int {
	return clampBudget(cfgval.IntCat(s.DB, "model.p2_budget_out", 300000), 300000)
}

// p2BudgetIn P2 输入硬上限 token（model.p2_budget_in，默认 100000）。
func (s *Service) p2BudgetIn() int {
	return clampBudget(cfgval.IntCat(s.DB, "model.p2_budget_in", 100000), 100000)
}

// capInputPrompt 输入硬上限：超预算时按 4 字符/token 截断并追加显式标记 + 服务端日志。
// 这是“最后一道闸”，正常情况下 100k token 预算不会被触发。
func (s *Service) capInputPrompt(label, prompt string, budgetTokens int) string {
	if budgetTokens <= 0 {
		return prompt
	}
	maxRunes := budgetTokens * 4
	r := []rune(prompt)
	if len(r) <= maxRunes {
		return prompt
	}
	marker := "\n\n[INPUT TRUNCATED: " + label + " input exceeds model budget_in=" + itoa(budgetTokens) + " tokens]"
	keep := maxRunes - len([]rune(marker))
	if keep < 0 {
		keep = 0
	}
	out := string(r[:keep]) + marker
	log.Printf("[resume] %s input truncated: %d chars > budget_in=%d tokens → %d chars（硬上限，已标记）",
		label, len(r), budgetTokens, len([]rune(out)))
	return out
}

// stdMonthlyPriceText 标准会员月付展示价（读 config_items，升级文案不再写死 $19.99）。
func (s *Service) stdMonthlyPriceText() string {
	amount := cfgval.Float(s.DB, "pricing.std_monthly.amount", 0)
	if amount <= 0 {
		amount = cfgval.Float(s.DB, "pricing.std_monthly", 19.99)
	}
	if cfgval.String(s.DB, "pricing.std_monthly.currency", "USD") == "CNY" {
		return fmt.Sprintf("¥%.2f", amount)
	}
	return fmt.Sprintf("$%.2f", amount)
}
