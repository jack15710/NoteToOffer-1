// smooth.go — v3.13.0 FR-A 分数贝叶斯平滑（全局口径）。
//
// 产品语义：分数 = 后验估计 = 在「先验锚定分 C」与「原始判分 raw」之间按证据量加权——
// 证据少偏向先验，证据多偏向判分；100 分是「完美简历」，任何有限证据都不该证明完美。
//
// 公式（A2，全部性质可单测）：
//
//	display = C + (raw − C) × n / (n + m)
//	raw 先钳到 [0,100]；n = 证据单元数；m = 先验强度（伪证据量）；C = 先验均值。
//
// 性质：
//  1. 100 是渐近线：m>0 且 C<100 ⇒ 任何有限 n 下 display < 100（raw=100、n=10⁶ 也只到 99.9999…）；
//  2. 单调性：raw↑ ⇒ display↑；n↑ 且 raw>C ⇒ display↑（多做事分数向真实收敛）；
//  3. 双向回归：raw>C 下压、raw<C 上拉（估计量本性；口径卡向用户说明）；
//  4. n=0 ⇒ display=C（防御：各出分点 n 恒 ≥1，此处仅数学完备）。
//
// 架构纪律（A5）：DB/历史快照/resume_history 全存 raw 不动；平滑只在服务端出分口统一执行；
// 客户端不做权威计算，只镜像公式做预览（同公式对账，FR8.8 模式）。
// enabled=false = 一键回滚直出 raw（admin kill-switch，改 server.json 即生效）。
package score

import "math"

// SmoothingCfg 平滑参数（server.json score.smoothing；零值=未配置）。
type SmoothingCfg struct {
	Enabled bool    `json:"enabled"`
	PriorC  float64 `json:"prior_c"` // 先验均值（零证据锚定分；默认 65）
	PriorM  float64 `json:"prior_m"` // 先验强度（伪证据量；默认 2）
}

// DefaultSmoothing 出厂缺省（config.fillDefaults 用；enabled 不回填——零值即关闭，是合法的 kill-switch 态）
var DefaultSmoothing = SmoothingCfg{Enabled: true, PriorC: 65, PriorM: 2}

// Valid 配置可平滑：m>0 且 0≤C<100（m≤0 时 w=1 退化为直出；C≥100 破坏渐近线性质）。
// 任一不满足按「不可平滑」处理直出 raw——宁可不平滑也不带病平滑（配置错误不改变分数语义）。
func (c SmoothingCfg) Valid() bool {
	return c.PriorM > 0 && c.PriorC >= 0 && c.PriorC < 100
}

func clamp0to100(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// Smooth 单值平滑。disabled/无效配置/raw 未变化 ⇒ 原样返回（钳到 [0,100]）。
// n 为证据单元数；n<0 按 0 处理（display=C）。
func Smooth(raw float64, n int, c SmoothingCfg) float64 {
	r := clamp0to100(raw)
	if !c.Enabled || !c.Valid() {
		return r
	}
	if n < 0 {
		n = 0
	}
	w := float64(n) / (float64(n) + c.PriorM)
	return c.PriorC + (r-c.PriorC)*w
}

// SmoothDiff 展示增量 = 平滑后终值 − 平滑后基值（账本「采纳即涨分」承诺在展示层保留；
// 增量可能 ≠ 账本 raw 增量——多出的部分是「证据变多」的奖励，口径卡说明）。
func SmoothDiff(rawFinal float64, nFinal int, rawBase float64, nBase int, c SmoothingCfg) float64 {
	return Smooth(rawFinal, nFinal, c) - Smooth(rawBase, nBase, c)
}

// Round1 保留一位小数（展示口径：所有「+N」徽标与过渡分值保留一位小数）。
func Round1(v float64) float64 {
	return math.Round(v*10) / 10
}

// RoundInt 取整显示（分数本体按现网习惯取整）。
func RoundInt(v float64) float64 {
	return math.Round(v)
}
