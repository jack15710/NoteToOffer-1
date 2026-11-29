// resume_struct.go — D1 定案：简历结构化段落组装（新组件，非复用）。
//
// 算法三条（附录 D1）：
//  ①按空行切段，段首若命中节标题词典（与 S11 resume_a.sections 同一词典：
//    教育/工作/项目/技能/总结/其他）则开新节；
//  ②段落 ID = {section_slug}_{节内序号}（edu/work/proj/skill/sum/other；
//    节标题含年份时带年份中段，如 work_2023_p2——p2 为该节内第 2 段）；
//  ③ID 稳定性 = 同一 dig 内按切分顺序稳定编号，不跨 dig 复用（幂等键是 dig_id）。
package roundtable

import (
        "regexp"
        "strings"
)

// StructParagraph 结构化段落（S30 输入；evidence_quote 的双闸落点）
type StructParagraph struct {
        ID      string `json:"id"`
        Section string `json:"section"`
        Text    string `json:"text"`
}

// sectionDict 节标题词典 → slug（S11 resume_a.sections 同词典：教育/工作/项目/技能/总结/其他）
var sectionDict = []struct {
        match string
        slug  string
        name  string
}{
        {"教育", "edu", "教育经历"},
        {"工作", "work", "工作经历"},
        {"项目", "proj", "项目经历"},
        {"技能", "skill", "技能"},
        {"总结", "sum", "个人总结"},
        {"其他", "other", "其他"},
}

var yearRe = regexp.MustCompile(`(19|20)\d{2}`)

// BuildResumeStruct 切分简历全文为带稳定 ID 的段落数组。
// 切分规则：\n\n（空行）为段落边界；段落本身较短时（如 bullet 行组），按行聚合到
// 段落级；段首行命中节标题词典则开新节。段落 ID 规则见文件头。
func BuildResumeStruct(resume string) []StructParagraph {
        resume = strings.ReplaceAll(strings.ReplaceAll(resume, "\r\n", "\n"), "\r", "\n")
        // 按空行（含多个空白行的边界）切段
        rawBlocks := splitBlocks(resume)

        type openSection struct {
                slug  string
                name  string
                year  string
                count int
        }
        cur := openSection{slug: "other", name: "其他", count: 0}
        var out []StructParagraph
        var buf []string // 当前段落聚合行

        flush := func() {
                text := strings.TrimSpace(strings.Join(buf, "\n"))
                buf = nil
                if text == "" {
                        return
                }
                cur.count++
                id := cur.slug
                if cur.year != "" {
                        id += "_" + cur.year
                }
                id += "_p" + itoa(cur.count)
                out = append(out, StructParagraph{ID: id, Section: cur.name, Text: text})
        }

        for _, block := range rawBlocks {
                block = strings.TrimSpace(block)
                if block == "" {
                        flush()
                        continue
                }
                first := firstLine(block)
                if hit := matchSection(first); hit != nil {
                        flush()
                        year := ""
                        if m := yearRe.FindString(first); m != "" {
                                year = m
                        }
                        cur = openSection{slug: hit.slug, name: hit.name, year: year, count: 0}
                        // 标题行之后的正文归该节第一段
                        rest := strings.TrimSpace(strings.TrimPrefix(block, first))
                        if rest != "" {
                                buf = append(buf, rest)
                                flush()
                        }
                        continue
                }
                buf = append(buf, block)
        }
        flush()
        // 兜底：完全无空行结构的简历（整段一坨 → 仅切出 1 段）→ 按行切成段落（仍走词典开节）
        if len(out) <= 1 && strings.Contains(strings.TrimSpace(resume), "\n") {
                out = nil
                cur = openSection{slug: "other", name: "其他", count: 0}
                for _, line := range strings.Split(resume, "\n") {
                        line = strings.TrimSpace(line)
                        if line == "" {
                                continue
                        }
                        if hit := matchSection(line); hit != nil {
                                year := ""
                                if m := yearRe.FindString(line); m != "" {
                                        year = m
                                }
                                cur = openSection{slug: hit.slug, name: hit.name, year: year, count: 0}
                                continue
                        }
                        buf = append(buf, line)
                        flush() // 行级兜底：每行一段（无空行可依）
                }
        }
        return out
}

// splitBlocks 按空行切段（连续 ≥2 个换行视为边界；单个换行留在段内）
func splitBlocks(s string) []string {
        norm := regexp.MustCompile(`\n[ \t]*\n+`)
        parts := norm.Split(s, -1)
        out := make([]string, 0, len(parts))
        for _, p := range parts {
                if strings.TrimSpace(p) != "" {
                        out = append(out, p)
                }
        }
        return out
}

func firstLine(s string) string {
        if i := strings.IndexByte(s, '\n'); i >= 0 {
                return s[:i]
        }
        return s
}

func matchSection(line string) *struct {
        match string
        slug  string
        name  string
} {
        line = strings.TrimSpace(line)
        if len([]rune(line)) > 30 { // 标题行不超 30 字
                return nil
        }
        trimmed := strings.Trim(strings.TrimSpace(line), "：: 、·—-|")
        for i := range sectionDict {
                if strings.Contains(trimmed, sectionDict[i].match) {
                        return &sectionDict[i]
                }
        }
        return nil
}

// ParagraphTextByID 段落 ID → 文本（evidence_quote 双闸的段落级断言用）
func ParagraphTextByID(paras []StructParagraph, id string) (string, bool) {
        for _, p := range paras {
                if p.ID == id {
                        return p.Text, true
                }
        }
        return "", false
}

func itoa(n int) string {
        if n == 0 {
                return "0"
        }
        neg := n < 0
        if neg {
                n = -n
        }
        var b [12]byte
        i := len(b)
        for n > 0 {
                i--
                b[i] = byte('0' + n%10)
                n /= 10
        }
        if neg {
                i--
                b[i] = '-'
        }
        return string(b[i:])
}
