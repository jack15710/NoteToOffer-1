// jsonrepair.go — v3.10.2 确定性 JSON 结构修复（glm-5.3 长 JSON 高频畸形，实测落盘样本驱动）。
//
// 纪律（与 R9/R12 一脉相承——确定性优先、宁缺毋假）：
//   - 只动「结构分隔符」（删多余闭合符 / 补缺失逗号 / 拼回提前闭合的根对象 / 丢弃纯闭合符尾巴），
//     且只发生在字符串边界之外——字符串内容（模型原话）一个字符都不动；
//   - 迭代修复（≤8 轮 + 错误签名去重防乒乓）：每轮按序尝试候选修法，
//     「整份 parse 成功」即收工；「错误位置发生变化」记为进展继续下一轮；无进展即弃修；
//   - 最终接受条件 = 整份 parse 成功；业务层校验（R12 三重校验）照常把闸，修不好绝不降级放行；
//   - 修复事件全程留痕（trace + 日志 + parse-fails 原文落盘），可观测、可审计。
//
// 实测模式（2026-11-02 v3.10.2 QA，样本 data/parse-fails/ 落盘）：
//   A. 分隔符位置多余闭合符 / 缺逗号
//      Go 错误：invalid character ']' / '}' / '"' after object key:value pair（after array element 同族）
//   B. 根对象提前闭合：完整文档后紧跟 ,"key":... 续写（Go: after top-level value）
//   C. 纯闭合符尾巴：文档已完整，末尾多打闭合符（Go: after top-level value 且尾巴非键值续写）
//   级联实测：同一份输出 A→C 连环（先多一个 ']'，删掉后末尾又多一个 '}'）。
package llm

import (
        "encoding/json"
        "fmt"
        "strings"
)

const maxRepairDepth = 6 // DFS 深度上限（级联修复轮数保护）

// repairStep 一个候选修法（结构级，零内容改动）。
type repairStep struct {
        text string
        note string
}

// RepairJSON 确定性结构修复入口（DFS 回溯搜索 + 死路备忘录）。
// 贪心「首个进展」会走进死胡同（实测：删除候选有进展但死路，替换候选才是正解）——
// 按优先级 DFS 尝试候选路径，整份 parse 成功即返回；全部路径不通则弃修。
// 深度上限 maxRepairDepth；签名（Offset|消息）去过重的死路不再重试。
// jerr 是 *json.SyntaxError 时才有修复机会；ok=false 表示修不动——调用方走原修复二发链。
func RepairJSON(text string, jerr error) (fixed string, ok bool, note string) {
        if _, isSyn := jerr.(*json.SyntaxError); !isSyn || len(text) == 0 {
                return text, false, ""
        }
        deadEnd := map[string]bool{} // 走不通的错误签名（跨分支共享剪枝）
        fixed, ok, notes := repairDFS(text, jerr.(*json.SyntaxError), deadEnd, nil, maxRepairDepth)
        if !ok {
                return text, false, ""
        }
        return fixed, true, fmt.Sprintf("%d 轮：%s", len(notes), strings.Join(notes, " → "))
}

// repairDFS 单条修复路径的深度搜索。返回 ok=true 时 fixed 为整份 parse 成功的修复产物。
func repairDFS(text string, se *json.SyntaxError, deadEnd map[string]bool, notes []string, depth int) (string, bool, []string) {
        if depth <= 0 {
                return "", false, nil
        }
        sig := fmt.Sprintf("%d|%s", se.Offset, se.Error())
        if deadEnd[sig] {
                return "", false, nil
        }
        // 先标记（防止环）；若本签名最终修好，调用方已返回，无需回滚标记——
        // 同一签名在任何路径下候选集相同，走不通就是走不通（备忘录安全）。
        deadEnd[sig] = true
        for _, c := range candidateRepairs(text, se) {
                if c.text == text {
                        continue
                }
                if parsesOK(c.text) {
                        return c.text, true, append(notes, c.note)
                }
                if se2, ok2 := reparseErr(c.text); ok2 {
                        if fixed, ok3, ns := repairDFS(c.text, se2, deadEnd, append(notes, c.note), depth-1); ok3 {
                                return fixed, true, ns
                        }
                }
        }
        return "", false, nil
}

// candidateRepairs 按优先级生成候选修法（全部要求修改点在字符串边界之外）。
// 顺序：删多余闭合符 → 补逗号 → 拼接续写 → 丢弃纯闭合符尾巴。
func candidateRepairs(text string, se *json.SyntaxError) []repairStep {
        var out []repairStep
        msg := se.Error()
        offInt := int(se.Offset)
        positions := []int{}
        for _, pos := range []int{offInt - 1, offInt, offInt + 1} {
                if pos >= 0 && pos < len(text) {
                        positions = append(positions, pos)
                }
        }
        ch, hasChar := offendingCharFromMsg(msg)
        topLevel := strings.Contains(msg, "after top-level value")
        // ① 删多余闭合符（仅闭合符；字符串外）
        if hasChar && (ch == ']' || ch == '}') {
                for _, pos := range positions {
                        if text[pos] == ch && outsideString(text, pos) {
                                out = append(out, repairStep{text: text[:pos] + text[pos+1:],
                                        note: fmt.Sprintf("删除偏移 %d 处多余 %q", pos, ch)})
                        }
                }
        }
        // ①' 括号类型替换（实测：模型把数组闭合 ] 写成 }——"after array element" 形态）
        // 仍是纯分隔符级改动（} ↔ ]），内容零触碰；整份 parse 通过才被最终接受。
        if hasChar && (ch == ']' || ch == '}') {
                alt := byte(']')
                if ch == ']' {
                        alt = '}'
                }
                for _, pos := range positions {
                        if text[pos] == ch && outsideString(text, pos) {
                                out = append(out, repairStep{text: text[:pos] + string(alt) + text[pos+1:],
                                        note: fmt.Sprintf("偏移 %d 处 %q 替换为 %q（括号类型纠正）", pos, ch, alt)})
                        }
                }
        }
        // ①'' 相邻闭合符转置（实测：模型把 "]}" 写成 "}]"——数组未闭合先闭了对象。
        // "invalid character '}' after array element" 家族的典型根源。）仍是纯分隔符级改动。
        for _, pos := range positions {
                if pos+1 < len(text) && outsideString(text, pos) {
                        pair := text[pos : pos+1] + text[pos+1:pos+2]
                        if pair == "}]" || pair == "]}" {
                                swapped := string(pair[1]) + string(pair[0])
                                out = append(out, repairStep{text: text[:pos] + swapped + text[pos+2:],
                                        note: fmt.Sprintf("偏移 %d 处 %q 转置为 %q", pos, pair, swapped)})
                        }
                }
        }
        if topLevel {
                // ② 拼接续写（根提前闭合 + ,"key":...）
                if s, ok, n := spliceOnce(text, se); ok {
                        out = append(out, repairStep{text: s, note: n})
                }
        } else {
                // ③ 补缺失逗号（值后紧跟下一个值/键；仅字符串外）
                if hasChar {
                        for _, pos := range positions {
                                if text[pos] == ch && outsideString(text, pos) {
                                        out = append(out, repairStep{text: text[:pos] + "," + text[pos:],
                                                note: fmt.Sprintf("偏移 %d 处 %q 前补逗号", pos, ch)})
                                }
                        }
                }
        }
        return out
}

// offendingCharFromMsg 从 Go 错误信息提取违规字符（invalid character 'X' ...）。
func offendingCharFromMsg(msg string) (byte, bool) {
        i := strings.Index(msg, "invalid character '")
        if i < 0 {
                return 0, false
        }
        j := i + len("invalid character '")
        if j >= len(msg) || msg[j] == '\'' {
                return 0, false
        }
        return msg[j], true
}

// outsideString 判断字节位置 pos 是否在字符串边界之外（扫描引号奇偶，尊重反斜杠转义）。
// 修改只允许发生在字符串外——字符串内容（模型原话）零改动纪律的落点。
func outsideString(text string, pos int) bool {
        inStr := false
        escaped := false
        for i := 0; i < pos && i < len(text); i++ {
                c := text[i]
                if escaped {
                        escaped = false
                        continue
                }
                switch c {
                case '\\':
                        if inStr {
                                escaped = true
                        }
                case '"':
                        inStr = !inStr
                }
        }
        return !inStr
}

// spliceOnce 模式 B/C 单步：在 extra-data 偏移处切开；尾巴先剥离开头的多余闭合符（≤4）。
// 剥完后：尾巴为空（纯闭合符尾巴=文档已完整）→ 丢弃尾巴；
// 尾巴以 "," 开头（键值续写）→ 去掉文档末尾的 '}'（提前闭合的根）再拼回。
func spliceOnce(text string, se *json.SyntaxError) (string, bool, string) {
        off := splitOffset(text, se)
        if off <= 0 || off >= len(text) {
                return text, false, ""
        }
        rest := text[off:]
        stripped := 0
        for stripped < 4 && len(rest) > 0 && (rest[0] == '}' || rest[0] == ']') {
                rest = rest[1:]
                stripped++
                rest = strings.TrimLeft(rest, " \t\r\n")
        }
        if strings.TrimSpace(rest) == "" {
                return strings.TrimRight(text[:off], " \t\r\n"), true,
                        fmt.Sprintf("丢弃尾部 %d 个多余闭合符（文档已完整）", stripped)
        }
        if !strings.HasPrefix(rest, ",") {
                return text, false, ""
        }
        end := strings.TrimRight(text[:off], " \t\r\n")
        if end == "" || end[len(end)-1] != '}' {
                return text, false, ""
        }
        note := fmt.Sprintf("根提前闭合拼接@%d", off)
        if stripped > 0 {
                note += fmt.Sprintf("（尾巴先剥离 %d 个多余闭合符）", stripped)
        }
        return end[:len(end)-1] + rest, true, note
}

// splitOffset 计算首个完整文档的结束偏移：以 ',' 所在位置为准（Offset 邻域两口径兼容）。
func splitOffset(text string, se *json.SyntaxError) int {
        for _, pos := range []int{int(se.Offset) - 1, int(se.Offset)} {
                if pos > 0 && pos < len(text) && text[pos] == ',' {
                        return pos
                }
        }
        return -1
}

func reparseErr(text string) (*json.SyntaxError, bool) {
        var v any
        if err := json.Unmarshal([]byte(text), &v); err != nil {
                if se, ok := err.(*json.SyntaxError); ok {
                        return se, true
                }
        }
        return nil, false
}

func parsesOK(text string) bool {
        var v any
        return json.Unmarshal([]byte(text), &v) == nil
}
