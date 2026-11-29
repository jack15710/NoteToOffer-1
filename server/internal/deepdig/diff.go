// diff.go — v3.14.0 FR-B：1+1 交付稿与快照原文的程序级行级 diff（确定性纯函数，零 LLM）。
//
// 纪律（PRD B1）：不信 LLM 自报——行级 LCS 匹配由程序完成；理由三级归类每块必有其一
// （「无解释差异」零容忍，R6 的程序级硬闸）：
//  1. confirmed（程序对账）：块文本含某条已确认补写（快照 ConfirmedLine.Text）→「你确认的补写织入（账本 +2）」；
//  2. explained（模型解释）：change_log 的 after 与块文本匹配（包含 或 编辑距离比 <0.3）→ 挂 LLM reason；
//  3. minor_rewrite 兜底：「表达升级（动词就高/术语对齐/量化改写），不改变事实」；
//     简历 2 孤立 remove → pivot_cut：「转向裁剪：与目标方向相关度不足（见重构思路）」。
package deepdig

import (
        "strings"
        "unicode"
)

/* ---------- 类型 ---------- */

// DiffStats 行级统计（免费层只下发 stats + 前 3 条改动标题——转化钩子，标题不含全文）
type DiffStats struct {
        Added     int `json:"added"`
        Rewritten int `json:"rewritten"`
        Removed   int `json:"removed"`
        Kept      int `json:"kept"`
        OrigLines int `json:"orig_lines"`
        NewLines  int `json:"new_lines"`
}

// DiffBlock 单块改动（点开看 reason；对照模式渲染红删线/绿底/灰显）
type DiffBlock struct {
        Op         string `json:"op"`          // keep | add | remove | rewrite
        Before     string `json:"before"`      // 被替换/被删行（keep/add 为空）
        After      string `json:"after"`       // 新行（remove/keep 的 after 为空或原行）
        ReasonKind string `json:"reason_kind"` // confirmed | explained | minor_rewrite | pivot_cut（keep 为空）
        Reason     string `json:"reason"`      // 人话解释（每块必有——无解释差异零容忍）
}

// DiffResult 生成时算好存 result_json（轮询零增量；旧产物无此字段 → 客户端隐藏对照开关）
type DiffResult struct {
        Stats  DiffStats   `json:"stats"`
        Blocks []DiffBlock `json:"blocks,omitempty"` // v3.14.1 FR-A6：omitempty——free 层对照只给 stats（nil 不再下发 null 键；iOS blocks 为 Optional 解码兼容）
}

/* ---------- 预处理 ---------- */

// diffNorm 行归一化：全角空白→半角、连续空白折叠、去首尾（匹配键用；展示保留原行）
func diffNorm(line string) string {
        s := strings.Map(func(r rune) rune {
                switch r {
                case 0x3000, 0x00A0: // 全角空格 / 不换行空格
                        return ' '
                }
                return r
        }, line)
        s = strings.Join(strings.Fields(s), " ")
        return strings.TrimSpace(s)
}

// diffLines 拆行（去空行）；返回 (展示行, 匹配键) 平行数组
func diffLines(text string) ([]string, []string) {
        raw := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
        disp := make([]string, 0, len(raw))
        keys := make([]string, 0, len(raw))
        for _, l := range raw {
                k := diffNorm(l)
                if k == "" {
                        continue
                }
                disp = append(disp, strings.TrimSpace(l))
                keys = append(keys, k)
        }
        return disp, keys
}

/* ---------- LCS（行级） ---------- */

// lcsMatch 返回 keys 的匹配下标对（i,j）序列（按 i 升序 = LCS 路径）
func lcsMatch(a, b []string) [][2]int {
        n, m := len(a), len(b)
        if n == 0 || m == 0 {
                return nil
        }
        // DP 表（uint16 足够：行数 < 65535）
        dp := make([][]uint32, n+1)
        for i := range dp {
                dp[i] = make([]uint32, m+1)
        }
        for i := n - 1; i >= 0; i-- {
                for j := m - 1; j >= 0; j-- {
                        if a[i] == b[j] {
                                dp[i][j] = dp[i+1][j+1] + 1
                        } else if dp[i+1][j] >= dp[i][j+1] {
                                dp[i][j] = dp[i+1][j]
                        } else {
                                dp[i][j] = dp[i][j+1]
                        }
                }
        }
        out := make([][2]int, 0, dp[0][0])
        i, j := 0, 0
        for i < n && j < m {
                if a[i] == b[j] {
                        out = append(out, [2]int{i, j})
                        i++
                        j++
                } else if dp[i+1][j] >= dp[i][j+1] {
                        i++
                } else {
                        j++
                }
        }
        return out
}

/* ---------- 编辑距离（explained 归类的模糊匹配） ---------- */

func editDistance(a, b string) int {
        ra, rb := []rune(a), []rune(b)
        n, m := len(ra), len(rb)
        if n == 0 {
                return m
        }
        if m == 0 {
                return n
        }
        prev := make([]int, m+1)
        cur := make([]int, m+1)
        for j := 0; j <= m; j++ {
                prev[j] = j
        }
        for i := 1; i <= n; i++ {
                cur[0] = i
                for j := 1; j <= m; j++ {
                        cost := 1
                        if ra[i-1] == rb[j-1] {
                                cost = 0
                        }
                        cur[j] = min3(prev[j-1]+cost, cur[j]+1, prev[j-1]+1)
                }
                prev, cur = cur, prev
        }
        return prev[m]
}

func min3(a, b, c int) int {
        if b < a {
                a = b
        }
        if c < a {
                a = c
        }
        return a
}

// similarText 包含关系 或 编辑距离比 <0.3（explained 归类口径）
func similarText(blockAfter, logAfter string) bool {
        la, lb := diffNorm(logAfter), diffNorm(blockAfter)
        if la == "" || lb == "" {
                return false
        }
        if strings.Contains(lb, la) || strings.Contains(la, lb) {
                return true
        }
        d := editDistance(la, lb)
        maxLen := len([]rune(la))
        if len([]rune(lb)) > maxLen {
                maxLen = len([]rune(lb))
        }
        if maxLen == 0 {
                return false
        }
        return float64(d)/float64(maxLen) < 0.3
}

/* ---------- 理由归类 ---------- */

const (
        reasonConfirmed    = "你确认的补写织入（账本 +2）"
        reasonMinorRewrite = "表达升级（动词就高/术语对齐/量化改写），不改变事实"
        reasonPivotCut     = "转向裁剪：与目标方向相关度不足（见重构思路）"
)

// classifyReason 单块归类：confirmed > explained > minor_rewrite/pivot_cut
func classifyReason(after string, confirmed []string, changeLog []ChangeLogItem, isResume2 bool) (kind, reason string) {
        for _, c := range confirmed {
                if c != "" && strings.Contains(diffNorm(after), diffNorm(c)) {
                        return "confirmed", reasonConfirmed
                }
        }
        for _, cl := range changeLog {
                if similarText(after, cl.After) {
                        kind = "explained"
                        reason = cl.Reason
                        if strings.TrimSpace(reason) == "" {
                                reason = reasonMinorRewrite
                        }
                        return kind, reason
                }
        }
        if isResume2 {
                return "", ""
        }
        return "minor_rewrite", reasonMinorRewrite
}

/* ---------- 主入口 ---------- */

// ComputeDiff 行级 diff：orig=快照原文，deliver=交付稿 full_text；
// confirmed=快照已确认补写文本列表（ConfirmedLine.Text）；changeLog=该简历的 change_log；
// isResume2=true 时孤立 remove 归 pivot_cut（转向裁剪）。
// 生成时算好存 result_json——轮询/查看零增量；跨代对照（版本史）复用同一函数。
func ComputeDiff(orig, deliver string, confirmed []string, changeLog []ChangeLogItem, isResume2 bool) *DiffResult {
        oDisp, oKeys := diffLines(orig)
        dDisp, dKeys := diffLines(deliver)

        res := &DiffResult{
                Stats: DiffStats{OrigLines: len(oDisp), NewLines: len(dDisp)},
        }
        blocks := make([]DiffBlock, 0, len(dDisp)+8)

        pairs := lcsMatch(oKeys, dKeys)
        oi, di := 0, 0
        emitRun := func(oFrom, oTo, dFrom, dTo int) { // 闭区间 [oFrom,oTo) × [dFrom,dTo)
                for oFrom < oTo || dFrom < dTo {
                        if oFrom < oTo && dFrom < dTo {
                                // 相邻 remove+add → rewrite（成对消耗）
                                b := oDisp[oFrom]
                                a := dDisp[dFrom]
                                kind, reason := classifyReason(a, confirmed, changeLog, isResume2)
                                if isResume2 && kind == "" {
                                        kind, reason = "minor_rewrite", reasonMinorRewrite // resume_2 rewrite 兜底
                                }
                                if kind == "" {
                                        kind, reason = "minor_rewrite", reasonMinorRewrite
                                }
                                blocks = append(blocks, DiffBlock{Op: "rewrite", Before: b, After: a, ReasonKind: kind, Reason: reason})
                                res.Stats.Rewritten++
                                oFrom++
                                dFrom++
                        } else if oFrom < oTo {
                                // 孤立 remove
                                kind, reason := "pivot_cut", reasonPivotCut
                                if !isResume2 {
                                        kind, reason = "minor_rewrite", reasonMinorRewrite // 简历 1 只增不改删——理论不出现，兜底同口径
                                }
                                blocks = append(blocks, DiffBlock{Op: "remove", Before: oDisp[oFrom], ReasonKind: kind, Reason: reason})
                                res.Stats.Removed++
                                oFrom++
                        } else {
                                // 纯 add
                                a := dDisp[dFrom]
                                kind, reason := classifyReason(a, confirmed, changeLog, isResume2)
                                if kind == "" {
                                        kind, reason = "minor_rewrite", reasonMinorRewrite
                                }
                                blocks = append(blocks, DiffBlock{Op: "add", After: a, ReasonKind: kind, Reason: reason})
                                res.Stats.Added++
                                dFrom++
                        }
                }
        }

        for _, p := range pairs {
                emitRun(oi, p[0], di, p[1])
                blocks = append(blocks, DiffBlock{Op: "keep", After: oDisp[p[0]]})
                res.Stats.Kept++
                oi = p[0] + 1
                di = p[1] + 1
        }
        emitRun(oi, len(oDisp), di, len(dDisp))

        res.Blocks = blocks
        return res
}

// DiffPreview 免费层投影：stats 数字 + 前 3 条改动标题（标题不含全文——D4 口径）
func DiffPreview(d *DiffResult) map[string]any {
        if d == nil {
                return nil
        }
        titles := make([]string, 0, 3)
        for _, b := range d.Blocks {
                if b.Op == "keep" || len(titles) >= 3 {
                        continue
                }
                switch b.Op {
                case "rewrite":
                        titles = append(titles, "改写 · "+clip(b.Before, 14)+" → "+clip(b.After, 18))
                case "add":
                        titles = append(titles, "新增 · "+clip(b.After, 24))
                case "remove":
                        titles = append(titles, "删除 · "+clip(b.Before, 24))
                }
        }
        return map[string]any{"stats": d.Stats, "titles": titles}
}

func clip(s string, n int) string {
        r := []rune(strings.TrimSpace(s))
        if len(r) <= n {
                return string(r)
        }
        return string(r[:n]) + "…"
}

var _ = unicode.IsSpace // 保持 unicode 引用（归一化演进时可能用到）
