// prior.go — v3.11.0 PRD v1.5 FR-D：历史交付简历版本库 + 重投三档（分数诚信）。
//
// 三档策略（全部服务端代码强制，提示词只配合——同内容同分是产品承诺，不赌模型自觉）：
//
//	· 原文重投（归一化 hash 命中历史行）  → 评分整体沿用历史：S11 仍跑（方向/差距可能变），
//	  但 resume/ability 总分与 R12 双卡还原历史快照（完全一致——换个账号/过两周复测分数对得上）；
//	· 只增不改（历史每行都还在新文本里）  → 账本续算语义：resume 不得低于历史（确定性钳制上调）；
//	· 其他改动（有删改）                  → ±2 噪声带：无理由的波动一律取历史值；有理由的
//	  下降（如删了关键证据）如实保留——但「有理由」由变动幅度>2 体现，模型说不清就取历史。
//
// 归一化口径与 iOS PasteResumeView.normalizedHash 逐条对齐：
// 去所有空白字符 + 全角→半角（U+FF01-FF5E 减 0xFEE0），sha256 前 12 位十六进制小写。
package deepdig

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"

	"pivotpath/server/internal/score"
)

/* ---------- 归一化与 hash（iOS 同口径） ---------- */

// normalizeResume 归一化：去所有空白 + 全角→半角（重投判定不敏感于排版与全半角差异）
func normalizeResume(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsSpace(r) { // 含 U+3000 全角空格
			continue
		}
		if r >= 0xFF01 && r <= 0xFF5E { // ！-～ → ASCII
			r -= 0xFEE0
		}
		b.WriteRune(r)
	}
	return b.String()
}

// resumeHash 归一化文本 sha256 前 12 位十六进制小写
func resumeHash(s string) string {
	sum := sha256.Sum256([]byte(normalizeResume(s)))
	return hex.EncodeToString(sum[:12])
}

// lineSet 非空行的归一化集合（「只增不改」判定：历史每一行仍在新文本中）
func lineSet(s string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, ln := range strings.Split(s, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		out[normalizeResume(ln)] = struct{}{}
	}
	return out
}

/* ---------- priorInfo 与查表 ---------- */

// priorInfo 重投判定的注入载荷（S11 prior 块 + enforcePrior 强制依据）
type priorInfo struct {
	Class     string  // exact | additive | other
	Date      string  // 历史版本日期（YYYY-MM-DD，注入文案用）
	Text      string  // 历史全文
	Resume    float64 // 历史 resume 分
	Ability   float64 // 历史 ability 分
	Card      []byte  // R12 双卡 JSON 快照 {resume:{...},ability:{...}}（可空）
	VersionID string  // 命中的 resume_history 行 id
}

// lookupPrior 重投判定：①归一化 hash 命中（任意来源，取最新）→ exact；
// ②未命中 → 取该账号最近一行历史（任意来源——通常是上次原文或上次优化版贴回）做行集合分类；
// ③无任何历史 → nil（首挖，正常评分）。
func (s *Service) lookupPrior(accountID, resumeText string) *priorInfo {
	h := resumeHash(resumeText)
	var id, src, fullText, scoresRaw, cardRaw, createdAt string
	err := s.DB.QueryRow(`SELECT id, source, full_text, scores, score_card, created_at
                        FROM resume_history WHERE account_id=? AND text_hash=? ORDER BY created_at DESC, rowid DESC LIMIT 1`,
		accountID, h).Scan(&id, &src, &fullText, &scoresRaw, &cardRaw, &createdAt)
	if err == nil {
		p := &priorInfo{Class: "exact", Date: createdAt[:10], Text: fullText, Card: []byte(cardRaw), VersionID: id}
		parseScores(scoresRaw, p)
		return p
	}
	// 无 hash 命中：取最近一行做 additive/other 分类
	var id2, src2, fullText2, scoresRaw2, cardRaw2, createdAt2 string
	err2 := s.DB.QueryRow(`SELECT id, source, full_text, scores, score_card, created_at
                        FROM resume_history WHERE account_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`,
		accountID).Scan(&id2, &src2, &fullText2, &scoresRaw2, &cardRaw2, &createdAt2)
	if err2 != nil {
		return nil
	}
	p := &priorInfo{Date: createdAt2[:10], Text: fullText2, Card: []byte(cardRaw2), VersionID: id2}
	parseScores(scoresRaw2, p)
	// 只增不改 = 历史每一（非空）行都出现在新文本中（把系统优化版贴回再补充 = 典型只增）
	priorLines := lineSet(fullText2)
	if len(priorLines) == 0 {
		p.Class = "other"
		return p
	}
	newLines := lineSet(resumeText)
	for ln := range priorLines {
		if _, ok := newLines[ln]; !ok {
			p.Class = "other"
			return p
		}
	}
	p.Class = "additive"
	return p
}

func parseScores(scoresRaw string, p *priorInfo) {
	if scoresRaw == "" {
		return
	}
	var sc struct {
		Resume  float64 `json:"resume"`
		Ability float64 `json:"ability"`
	}
	if json.Unmarshal([]byte(scoresRaw), &sc) == nil {
		p.Resume, p.Ability = sc.Resume, sc.Ability
	}
}

/* ---------- S11 注入（vars["prior"]——模板恒引用，无历史时注入占位说明） ---------- */

func priorDiscipline(p *priorInfo) string {
	if p == nil {
		return "（无历史版本——本次为首挖或无匹配，正常评分。）"
	}
	head := fmt.Sprintf("历史版本（%s 深挖，resume=%d / ability=%d）：\n%s\n", p.Date, int(p.Resume), int(p.Ability), p.Text)
	switch p.Class {
	case "exact":
		return "【评分连续性·原文重投】本次输入与历史版本完全一致（系统已校验）。\n" +
			"纪律：同内容同维度分；resume 总分必须等于 " + fmt.Sprint(int(p.Resume)) +
			"，ability 总分必须等于 " + fmt.Sprint(int(p.Ability)) +
			"（方向卡/差距清单/体检卡照常生成——它们可以随市场认知更新，分数不漂移）。\n" + head
	case "additive":
		return "【评分连续性·只增不改】本次输入在历史版本基础上只新增了内容（系统已校验：历史每行都还在）。\n" +
			"纪律：已有内容对应维度分不得低于历史；新增证据只加不减；resume 总分不得低于 " + fmt.Sprint(int(p.Resume)) + "。\n" + head
	default:
		return "【评分连续性·有删改】本次输入相对历史版本有删改。\n" +
			"纪律：分数变动必须逐维能指认由哪处改动导致；指不出的维度维持历史分（±2 分视为噪声，一律取历史值）；" +
			"有理由的下降（如删了关键证据）如实展示。\n" + head
	}
}

/* ---------- 服务端强制（分数诚信硬闸） ---------- */

type priorCards struct {
	Resume  *score.ScoreCard `json:"resume"`
	Ability *score.ScoreCard `json:"ability"`
}

// enforcePrior S11 产物落库前的确定性强制。返回备注（trace 用；空=无需强制）。
//
//	exact   → resume/ability 总分 + R12 双卡整体还原历史快照（完全一致）；
//	additive→ resume < 历史 时钳制上调（卡总分同步）；
//	other   → |Δresume| ≤ 2 取历史值；逐维 |Δ| ≤ 2 同维取历史值（历史卡在场时）。
func enforcePrior(f1 *Fire1, p *priorInfo) string {
	if p == nil || f1 == nil {
		return ""
	}
	switch p.Class {
	case "exact":
		note := fmt.Sprintf("原文重投：resume %d→%d · ability %d→%d（沿用历史）",
			int(f1.Scores.Resume), int(p.Resume), int(f1.Scores.Ability), int(p.Ability))
		f1.Scores.Resume, f1.Scores.Ability = p.Resume, p.Ability
		if len(p.Card) > 0 {
			var cards priorCards
			if json.Unmarshal(p.Card, &cards) == nil {
				if cards.Resume != nil {
					f1.ScoreCards.Resume = cards.Resume
				}
				if cards.Ability != nil {
					f1.ScoreCards.Ability = cards.Ability
				}
			}
		}
		if f1.ScoreCards.Resume != nil {
			f1.ScoreCards.Resume.Total = p.Resume
		}
		if f1.ScoreCards.Ability != nil {
			f1.ScoreCards.Ability.Total = p.Ability
		}
		return note
	case "additive":
		if f1.Scores.Resume < p.Resume {
			note := fmt.Sprintf("只增不改：resume %d 低于历史 %d → 钳制上调", int(f1.Scores.Resume), int(p.Resume))
			f1.Scores.Resume = p.Resume
			if f1.ScoreCards.Resume != nil {
				f1.ScoreCards.Resume.Total = p.Resume
			}
			return note
		}
		return ""
	default: // other：±2 噪声带
		note := ""
		if d := f1.Scores.Resume - p.Resume; d >= -2 && d <= 2 && f1.Scores.Resume != p.Resume {
			note += fmt.Sprintf("噪声带：resume %d→%d（|Δ|≤2 取历史值）", int(f1.Scores.Resume), int(p.Resume))
			f1.Scores.Resume = p.Resume
			if f1.ScoreCards.Resume != nil {
				f1.ScoreCards.Resume.Total = p.Resume
			}
		}
		// 逐维噪声带（历史卡在场时）：同维 |Δ|≤2 取历史分
		if len(p.Card) > 0 && f1.ScoreCards.Resume != nil {
			var cards priorCards
			if json.Unmarshal(p.Card, &cards) == nil && cards.Resume != nil {
				for i := range f1.ScoreCards.Resume.Dimensions {
					for j := range cards.Resume.Dimensions {
						if f1.ScoreCards.Resume.Dimensions[i].Name == cards.Resume.Dimensions[j].Name {
							cur, old := f1.ScoreCards.Resume.Dimensions[i].Score, cards.Resume.Dimensions[j].Score
							if d := cur - old; d >= -2 && d <= 2 && cur != old {
								f1.ScoreCards.Resume.Dimensions[i].Score = old
							}
						}
					}
				}
			}
		}
		return note
	}
}

/* ---------- 版本库写入与查询 ---------- */

// writeHistoryRow 版本库写入（幂等：同 dig+source 已存在则跳过）
// writeHistoryRow 版本库写入（v3.14.0 FR-B B6：幂等跳过 → 版本递增）。
// 同 dig+source 重生成 → 追加新行 generation = MAX(generation)+1（不再跳过——版本史
// 随每次重生成演进；历史行带版本序号，首行（最新）标「当前交付版」由 ResumeHistory 计算）。
func (s *Service) writeHistoryRow(accountID, digID, source, parentID, fullText, scoresJSON, cardJSON, position string) {
	if strings.TrimSpace(fullText) == "" {
		return
	}
	var gen int
	_ = s.DB.QueryRow(`SELECT COALESCE(MAX(generation),0)+1 FROM resume_history WHERE dig_id=? AND source=?`, digID, source).Scan(&gen)
	vid, _ := newID("ver")
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,full_text,text_hash,scores,score_card,generation,position,created_at)
                        VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		vid, accountID, digID, source, parentID, fullText, resumeHash(fullText), scoresJSON, cardJSON, gen, position, now)
}

// writeOriginalHistory dig 单 reported 时写 original 行（原始输入 + 终分 + R12 双卡快照）
func (s *Service) writeOriginalHistory(accountID, digID, resume string, f1 *Fire1) {
	scores, _ := json.Marshal(map[string]any{"resume": f1.Scores.Resume, "ability": f1.Scores.Ability})
	card, _ := json.Marshal(map[string]any{"resume": f1.ScoreCards.Resume, "ability": f1.ScoreCards.Ability})
	s.writeHistoryRow(accountID, digID, "original", "", resume, string(scores), string(card), primaryDirection(f1))
}

// primaryDirection 首方向=主方向（方向岗位快照——简历版本创建时冻结）。
func primaryDirection(f1 *Fire1) string {
	if f1 != nil && len(f1.Directions) > 0 {
		return strings.TrimSpace(f1.Directions[0].Title)
	}
	return ""
}

// deriveResumePosition 版本岗位来源（按优先级）：
// ① 已有 position 快照；② directions.title（direction_id）；③ direction_cards 最新 deep_dig 的首卡。
func (s *Service) deriveResumePosition(accountID, digID, directionID string) string {
	if directionID != "" {
		var t string
		if s.DB.QueryRow(`SELECT title FROM directions WHERE id=? AND account_id=?`, directionID, accountID).Scan(&t) == nil && strings.TrimSpace(t) != "" {
			return strings.TrimSpace(t)
		}
	}
	if digID != "" {
		var t string
		// 注意：direction_cards 的列名是 deep_dig_id（历史 schema），不是 dig_id。
		if s.DB.QueryRow(`SELECT title FROM direction_cards WHERE deep_dig_id=? ORDER BY rank LIMIT 1`, digID).Scan(&t) == nil && strings.TrimSpace(t) != "" {
			return strings.TrimSpace(t)
		}
	}
	return ""
}

// digPosition 该 dig 下已落库简历版本的岗位快照（1+1 两版共用）。
func (s *Service) digPosition(accountID, digID string) string {
	var pos, dirID string
	_ = s.DB.QueryRow(`SELECT COALESCE(position,''), COALESCE(direction_id,'') FROM resume_history
                WHERE account_id=? AND dig_id=? AND COALESCE(position,'')<>'' ORDER BY created_at DESC, rowid DESC LIMIT 1`,
		accountID, digID).Scan(&pos, &dirID)
	if strings.TrimSpace(pos) != "" {
		return strings.TrimSpace(pos)
	}
	return s.deriveResumePosition(accountID, digID, dirID)
}

// originalHistoryID 该 dig 的 original 行 id（resume_1/2 的 parent；无则空）
func (s *Service) originalHistoryID(digID string) string {
	var id string
	_ = s.DB.QueryRow(`SELECT id FROM resume_history WHERE dig_id=? AND source='original' LIMIT 1`, digID).Scan(&id)
	return id
}

// ResumeHistory 版本史（iOS 简历枢纽「版本史」区块 + 输入页重投提示的共用端点；
// 倒序 50 条；score_card 快照不下发——列表页只展示来源/日期/分数，全文 sheet 只读 full_text）。
// v3.14.1 FR-A6：resume_1/resume_2 是付费交付物——free 层不下发 full_text（对齐 1+1 页免费层口径：
// 只给分数/摘要元信息）；original/user_import 是用户自己的原文，不受影响。
//
// v7.1 r13 版本线：返回 is_master / variant_of / variant_mode / template_id，并统一标记 is_current。
// 当前版本判定（单一事实源 = resume_history.is_master）：
//  1. 最新一条 is_master=1 为当前版本（v7.1 review_rewrite 每次生成只保留一条，写新行同事务清旧行）；
//  2. 兼容旧数据里可能存在的多条 is_master=1：列表按时间倒序，只有最新一条保留 master/current，
//     更早的按历史版本下发（不再让客户端看到多个“当前版本”）；
//  3. 完全没有 master 的旧账号：沿用 v3.14.0 口径，最新一条 resume_1/resume_2 视为当前交付版。
func (s *Service) ResumeHistory(accountID, tier string) (map[string]any, error) {
	rows, err := s.DB.Query(`SELECT id, source, dig_id, created_at, scores, text_hash, full_text, COALESCE(generation,0),
			COALESCE(position,''), COALESCE(direction_id,''), COALESCE(is_master,0), COALESCE(variant_of,''),
			COALESCE(variant_mode,''), COALESCE(template_id,'')
                        FROM resume_history WHERE account_id=? ORDER BY created_at DESC, rowid DESC LIMIT 50`, accountID)
	if err != nil {
		return nil, derr("INTERNAL", err.Error())
	}
	defer rows.Close()
	out := make([]map[string]any, 0, 16)
	masterSeen := false
	for rows.Next() {
		var id, src, digID, createdAt, scoresRaw, hash, full, position, directionID, variantOf, variantMode, templateID string
		var gen, master int
		if rows.Scan(&id, &src, &digID, &createdAt, &scoresRaw, &hash, &full, &gen, &position, &directionID,
			&master, &variantOf, &variantMode, &templateID) != nil {
			continue
		}
		// v5.0.4：旧行岗位补写（惰性；不阻塞列表）
		if strings.TrimSpace(position) == "" {
			if p := s.deriveResumePosition(accountID, digID, directionID); p != "" {
				position = p
				_, _ = s.DB.Exec(`UPDATE resume_history SET position=? WHERE id=?`, p, id)
			}
		}
		// v3.14.1 FR-A6：free 层付费交付物（resume_1/2）截断 full_text（付费墙在这条路上不再失效）
		if tier == "free" && (src == "resume_1" || src == "resume_2") {
			full = ""
		}
		isMaster := master == 1
		isCurrent := false
		if isMaster {
			if !masterSeen {
				// 最新 master：当前版本。
				masterSeen = true
				isCurrent = true
			} else {
				// 旧数据多 master：更早的行降级为历史版本，保证客户端只看到一个当前版本。
				isMaster = false
			}
		}
		item := map[string]any{
			"id": id, "source": src, "dig_id": digID,
			"created_at": createdAt, "text_hash": hash, "full_text": full,
			"generation": gen, "position": position, "direction_id": directionID,
			"is_master": isMaster, "is_current": isCurrent,
			"variant_of": variantOf, "variant_mode": variantMode, "template_id": templateID,
		}
		if scoresRaw != "" {
			var sc map[string]any
			if json.Unmarshal([]byte(scoresRaw), &sc) == nil {
				item["scores"] = sc
			}
		}
		out = append(out, item)
	}
	// 兼容旧账号：完全没有 master 时，沿用「最新 resume_1/2 = 当前交付版」。
	if !masterSeen {
		for _, it := range out {
			src, _ := it["source"].(string)
			if src == "resume_1" || src == "resume_2" {
				it["is_current"] = true
				break
			}
		}
	}
	return map[string]any{"versions": out}, nil
}

// historyHashes 账号维度 hash→日期 映射（输入页重投提示用；iOS 亦可本地比对）
func (s *Service) historyHashes(accountID string) map[string]string {
	rows, err := s.DB.Query(`SELECT text_hash, created_at FROM resume_history WHERE account_id=? ORDER BY created_at DESC LIMIT 100`, accountID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var h, c string
		if rows.Scan(&h, &c) == nil && len(c) >= 10 {
			out[h] = c[:10]
		}
	}
	return out
}

var _ = sql.ErrNoRows // 保持 database/sql 引用（lookupPrior 演进时可能用到）

/* ---------- v3.14.0 FR-B B6-3：历史行导出 + 相邻版本跨代对照 ---------- */

// HistoryRowExport 版本史单行导出（纯文本附件；归属校验；版本全文 sheet 的「导出」按钮数据源）。
// v3.14.1 FR-A6：resume_1/resume_2 为付费交付物——free 层导出直接 403（ENTITLEMENT_MISSING）；
// original/user_import（用户自己的原文）不受影响。
func (s *Service) HistoryRowExport(accountID, rowID, tier string) (string, string, error) {
	var src, full, createdAt string
	qerr := s.DB.QueryRow(`SELECT source, full_text, created_at FROM resume_history WHERE id=? AND account_id=?`, rowID, accountID).
		Scan(&src, &full, &createdAt)
	if qerr == sql.ErrNoRows {
		return "", "", derr("NOT_FOUND", "版本不存在")
	}
	if qerr != nil {
		return "", "", derr("INTERNAL", qerr.Error())
	}
	if tier == "free" && (src == "resume_1" || src == "resume_2") {
		return "", "", derr("ENTITLEMENT_MISSING", "新简历导出属于 Pro 订阅权益（¥29.7/季，两版同交付）")
	}
	var b strings.Builder
	b.WriteString("PivotPath 简历版本 · " + src + " · " + createdAt + "\n")
	b.WriteString(strings.Repeat("=", 40) + "\n\n")
	b.WriteString(full + "\n")
	return src, b.String(), nil
}

// HistoryRowDiff 相邻两版本跨代对照（复用 ComputeDiff 同一能力；original vs resume_1 等任意两行）。
// v3.14.1 FR-A6：free 层只返回 stats（对照明细 blocks 是付费交付物的一部分）；
// 两侧均在 original/user_import（用户自己的原文）时不受影响。
func (s *Service) HistoryRowDiff(accountID, leftID, rightID, tier string) (*DiffResult, error) {
	getRow := func(id string) (string, string, error) {
		var src, full string
		qerr := s.DB.QueryRow(`SELECT source, full_text FROM resume_history WHERE id=? AND account_id=?`, id, accountID).
			Scan(&src, &full)
		if qerr == sql.ErrNoRows {
			return "", "", derr("NOT_FOUND", "版本不存在："+id)
		}
		if qerr != nil {
			return "", "", derr("INTERNAL", qerr.Error())
		}
		return src, full, nil
	}
	lsrc, ltext, lerr := getRow(leftID)
	if lerr != nil {
		return nil, lerr
	}
	rsrc, rtext, rerr := getRow(rightID)
	if rerr != nil {
		return nil, rerr
	}
	// v3.14.1 FR-A6：free 层付费交付物对照只给 stats（不返回 blocks）
	if tier == "free" && ((lsrc == "resume_1" || lsrc == "resume_2") || (rsrc == "resume_1" || rsrc == "resume_2")) {
		d := ComputeDiff(ltext, rtext, nil, nil, strings.Contains(rsrc, "resume_2"))
		return &DiffResult{Stats: d.Stats}, nil
	}
	// isResume2：右侧（新侧）为转向定制产物时，孤立 remove 归 pivot_cut
	isR2 := strings.Contains(rsrc, "resume_2")
	return ComputeDiff(ltext, rtext, nil, nil, isR2), nil
}

// PreviewText v9.15.2：所有者预览全文（不做 free 层截断；导出仍由客户端付费墙把闸）。
// 模板选择页需要全文渲染缩略图；历史列表的 free 截断只用于导出交付物。
func (s *Service) PreviewText(accountID, versionID string) (string, error) {
	var payload string
	err := s.DB.QueryRow(`SELECT payload_json FROM resume_versions WHERE id=? AND account_id=?`, versionID, accountID).Scan(&payload)
	if err != nil {
		return "", derr("NOT_FOUND", "版本不存在")
	}
	var doc struct {
		FullText string `json:"full_text"`
	}
	if err := json.Unmarshal([]byte(payload), &doc); err != nil {
		return "", derr("INTERNAL", "版本内容解析失败")
	}
	return doc.FullText, nil
}
