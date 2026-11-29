// assemble_edited.go — v4.2 F1（P0-1）：编辑后简历织入（重评与投递预演共用的共享函数）。
//
// 裁决（PRD F1 修复规格第 1-2 条）：
//   - 「编辑后简历」= 原始简历文本 + 圆桌意见管线（roundtable_opinions）已落地编辑的织入；
//     1+1 管线产物（resume_1/resume_2）是独立新版本，不参与织入；
//     FreezeSnapshot.Resume 存的是原文、S32 的 buildFactsText 是事实清单——都不是编辑后简历。
//   - 织入算法：取该 dig 全部 op_ 账本中 status ∈ {edited, accepted} 且带 edited_text 的条目，
//     按 resume_line_ref 定位原文段落做替换；同一行多条意见按账本顺序（processed_at, rowid）
//     后写覆盖，覆盖发生时登记 conflict 计数；无任何已落地编辑 → 返回原文（零编辑分支判定依据）。
package roundtable

import (
        "crypto/sha256"
        "database/sql"
        "encoding/hex"
        "log"
        "strings"
)

// EditedResume 织入结果（F1 + D13 共用契约）。
type EditedResume struct {
        Text       string   // 织入后文本（零编辑时 = 原文，逐字节一致）
        Hash       string   // 织入文本哈希（与 deep_digs.resume_hash 同算法：sha256 前 12 字节 hex）
        AppliedIDs []string // 已应用意见 id（账本顺序）
        Conflicts  int      // 同段落多条意见后写覆盖次数
        Edited     bool     // 是否存在已落地编辑（false = 零编辑分支）
}

// AssembleEditedResume 织入圆桌意见管线的已落地编辑（F1 裁决的共享函数；
// D13 投递预演的 used_text 与本函数同源）。
func (s *Service) AssembleEditedResume(digID string) (EditedResume, error) {
        return AssembleEditedResumeDB(s.DB, digID)
}

// AssembleEditedResumeDB 包级织入函数（deepdig/screening.go 复用——roundtable 不 import
// deepdig 的包循环纪律下，D13 服务端经此共享 F1 织入算法，保证 used_text 单一实现）。
func AssembleEditedResumeDB(db *sql.DB, digID string) (EditedResume, error) {
        var resumeRaw string
        if err := db.QueryRow(`SELECT COALESCE(resume_text,'') FROM deep_digs WHERE id=?`, digID).Scan(&resumeRaw); err != nil {
                if err == sql.ErrNoRows {
                        return EditedResume{}, rtErr("NOT_FOUND", "深挖单不存在：" + digID)
                }
                return EditedResume{}, rtErr("INTERNAL", err.Error())
        }
        // 已落地编辑（status ∈ {edited,accepted} 且 edited_text 非空），账本顺序后写覆盖
        rows, err := db.Query(`SELECT id, resume_line_ref, edited_text FROM roundtable_opinions
                WHERE dig_id=? AND status IN ('edited','accepted') AND COALESCE(edited_text,'') != ''
                ORDER BY COALESCE(processed_at,''), rowid`, digID)
        if err != nil {
                return EditedResume{}, rtErr("INTERNAL", err.Error())
        }
        defer rows.Close()
        edits := map[string]string{} // resume_line_ref -> edited_text（后写覆盖）
        applied := []string{}
        conflicts := 0
        for rows.Next() {
                var id, ref, text string
                if err := rows.Scan(&id, &ref, &text); err != nil {
                        continue
                }
                if _, dup := edits[ref]; dup {
                        conflicts++
                }
                edits[ref] = text
                applied = append(applied, id)
        }
        out := EditedResume{Text: resumeRaw, AppliedIDs: applied, Conflicts: conflicts}
        if len(edits) == 0 {
                out.Hash = ResumeHashOf(resumeRaw)
                return out, nil // 零编辑：返回原文（判定依据 = 织入结果与原文一致）
        }
        out.Text = applyEditsToResume(resumeRaw, edits)
        out.Edited = true
        out.Hash = ResumeHashOf(out.Text)
        if conflicts > 0 {
                // 覆盖登记：job 日志口径（conflict 计数进 StartRereview 的落库日志）
                logConflictWeave(digID, conflicts)
        }
        return out, nil
}

// ResumeHashOf 简历文本哈希（与 deep_digs.resume_hash 同算法：SHA-256 十六进制取前 12 字节 = 24 hex）
func ResumeHashOf(text string) string {
        sum := sha256.Sum256([]byte(text))
        return hex.EncodeToString(sum[:12])
}

func logConflictWeave(digID string, conflicts int) {
        log.Printf("[roundtable] 织入覆盖 dig=%s：%d 处同段落多意见按账本顺序后写覆盖", digID, conflicts)
}

/* ---------- 织入行走（与 BuildResumeStruct 同构切段，保留节标题与段落边界） ---------- */

// wovenParagraph 带结构的织入段（header = 段前节标题行，空 = 无标题）
type wovenParagraph struct {
        header string
        id     string
        text   string
}

// buildWovenParagraphs 与 BuildResumeStruct 完全同构的行走（含行级兜底），
// 但额外保留每个段落前的节标题行（BuildResumeStruct 会把标题行消费为节标记）。
func buildWovenParagraphs(resume string) []wovenParagraph {
        resume = strings.ReplaceAll(strings.ReplaceAll(resume, "\r\n", "\n"), "\r", "\n")
        rawBlocks := splitBlocks(resume)

        type openSection struct {
                slug  string
                name  string
                year  string
                count int
        }
        cur := openSection{slug: "other", name: "其他", count: 0}
        var out []wovenParagraph
        var buf []string
        var header string // 当前段落聚合块的节标题行（空=无）

        paraID := func() string {
                cur.count++
                id := cur.slug
                if cur.year != "" {
                        id += "_" + cur.year
                }
                id += "_p" + itoa(cur.count)
                return id
        }
        flush := func() {
                text := strings.TrimSpace(strings.Join(buf, "\n"))
                h := header
                buf = nil
                header = ""
                if text == "" {
                        return
                }
                out = append(out, wovenParagraph{header: h, id: paraID(), text: text})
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
                        rest := strings.TrimSpace(strings.TrimPrefix(block, first))
                        if rest != "" {
                                header = first
                                buf = append(buf, rest)
                                flush()
                        }
                        continue
                }
                buf = append(buf, block)
        }
        flush()
        // 行级兜底（与 BuildResumeStruct 同款：无空行结构的简历按行切）
        if len(out) <= 1 && strings.Contains(strings.TrimSpace(resume), "\n") {
                out = nil
                cur = openSection{slug: "other", name: "其他", count: 0}
                buf = nil
                header = ""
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
                        header = ""
                        flush()
                }
        }
        return out
}

// applyEditsToResume 把段落级编辑织回原文：保留节标题与段落边界结构；
// 命中段替换为 edited_text，未命中段原样保留；段落间以空行连接。
func applyEditsToResume(resume string, edits map[string]string) string {
        paras := buildWovenParagraphs(resume)
        if len(paras) == 0 {
                return resume
        }
        pieces := make([]string, 0, len(paras)*2)
        for _, p := range paras {
                text := p.text
                if edited, ok := edits[p.id]; ok && strings.TrimSpace(edited) != "" {
                        text = strings.TrimSpace(edited)
                }
                if p.header != "" {
                        pieces = append(pieces, p.header)
                }
                pieces = append(pieces, text)
        }
        return strings.Join(pieces, "\n\n")
}
