// resume_routes.go — 简历草稿路由组（v3.9.15：粘贴即时落库 + 指纹 + 文件解析）。
//
// 需求纪律（用户原话）：
//
//	「一点用户黏贴进来，就要立即保存在后端并生成简历指纹，用户任何再次进来都可以直接导入这个简历」
//	——草稿与 deep_digs 分离：深挖表只在「开挖」时落库，草稿表粘贴即存；
//	  每账号一份活跃草稿（account_id 主键 upsert），指纹 = SHA-256 前 16 hex。
//
// 文件上传（需求 4）：PDF/TXT 端侧解析（iOS PDFKit 原生可靠），DOCX 传服务端
// 提取 word/document.xml 的 <w:t> 文本节点（archive/zip + encoding/xml，零第三方库）。
package httpapi

import (
	"archive/zip"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"pivotpath/server/internal/account"
)

func (s *Server) routesResume() {
	m := s.mux
	// 软鉴权（与 deepdig 同策略）：付费墙前动线永不断——设备号静默建号即可存草稿
	m.HandleFunc("POST /api/resume/draft", s.requireAuthOrDevice(s.handleResumeDraftSave))
	m.HandleFunc("GET /api/resume/draft", s.requireAuthOrDevice(s.handleResumeDraftLoad))
	m.HandleFunc("POST /api/resume/parse", s.requireAuthOrDevice(s.handleResumeParse))
	// v3.11.0 PRD v1.5 FR-D：历史交付简历版本库（简历枢纽「版本史」+ 输入页重投提示共用）
	m.HandleFunc("GET /api/resume/history", s.requireAuthOrDevice(s.handleResumeHistory))
	// v7.1 r25（IV-P0-02）：upload 等无岗位版本在面试首页「绑定岗位/方向」后写回。
	m.HandleFunc("PUT /api/resume/history/{id}/direction", s.requireAuthOrDevice(s.handleHistoryDirectionSet))
	// v7.1 r28：某简历版本的评审资产（五席描述/问题/风险/证据/摘要）——面试 Create 复用同一份。
	// auth + owner：他人版本与不存在同为 404；无资产 404。
	m.HandleFunc("GET /api/resume/history/{id}/review-asset", s.requireAuthOrDevice(s.handleHistoryReviewAsset))
}

// handleResumeHistory 版本史（倒序 50 条：来源/日期/分数/hash/全文）
func (s *Server) handleResumeHistory(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	// v7.1 r25（IV-P0-02）：旧版本岗位/方向安全回填后再下发（新版本已在写入时落库）。
	if s.Dig != nil {
		s.Dig.BackfillResumeHistoryMeta(acc.ID)
	}
	v, err := s.Dig.ResumeHistory(acc.ID, s.tier(acc.ID)) // v3.14.1 FR-A6：free 层付费交付物截断
	if err != nil {
		writeDigErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

// handleHistoryDirectionSet PUT /api/resume/history/{id}/direction
// 入参 {"position":"...","direction_id":"..."}；至少一个非空。归属校验：他人版本返回 404。
// direction_id 必须是本账号 active 方向；只给方向时用方向标题补 position，只给岗位时同名方向自动补。
func (s *Server) handleHistoryDirectionSet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Position    string `json:"position"`
		DirectionID string `json:"direction_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法（position / direction_id）")
		return
	}
	v, err := s.Resume.SetHistoryDirection(acc.ID, r.PathValue("id"), req.Position, req.DirectionID)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

// handleHistoryReviewAsset GET /api/resume/history/{id}/review-asset?seat=vera
//
// 作用：把「这次评审对应的简历版本」的五席描述/排查问题/风险/证据稳定取出，供面试 Create
// 以及后续场景（报告、复盘、诊断）复用。只读：不回写简历/评审；无资产 404。
// owner 过滤在 Service 层完成（不属于本账号 = 404，不泄露存在性）。
func (s *Server) handleHistoryReviewAsset(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少简历版本 id")
		return
	}
	if s.Resume == nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "not found")
		return
	}
	// 旧版本懒回填：只从 rewrite_runs/variant_runs 的确定性来源推导；找不到就 404。
	if err := s.Resume.EnsureReviewAsset(acc.ID, id); err != nil && !errors.Is(err, sql.ErrNoRows) {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "评审资产读取失败")
		return
	}
	v, err := s.Resume.ReviewAssetPayload(acc.ID, id, r.URL.Query().Get("seat"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

// fingerprint 简历内容指纹（SHA-256 前 16 hex——同内容同指纹，改一个字即变）
func fingerprint(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])[:16]
}

// handleResumeDraftSave 粘贴即存（upsert 每账号一份活跃草稿）
func (s *Server) handleResumeDraftSave(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	req.Text = strings.TrimSpace(req.Text)
	if n := len([]rune(req.Text)); n < 10 {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "草稿太短（≥10 字才保存）")
		return
	}
	// 与深挖同口径截断（input_limits.resume，防滥用）
	ic := s.inputClamp()
	req.Text = clampRunes(req.Text, ic.resume)
	fp := fingerprint(req.Text)
	now := time.Now().Format(time.RFC3339)
	if _, err := s.Store.DB.Exec(`INSERT INTO resume_drafts(account_id, text, fingerprint, updated_at)
                VALUES(?,?,?,?)
                ON CONFLICT(account_id) DO UPDATE SET text=excluded.text, fingerprint=excluded.fingerprint, updated_at=excluded.updated_at`,
		acc.ID, req.Text, fp, now); err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "草稿保存失败")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"text":        req.Text, // v3.14.1 FR-E1：iOS ResumeDraftBox 的 text 非可选——回包补齐，否则解码必败（「正在保存…」永挂）
		"fingerprint": fp,
		"updated_at":  now,
		"chars":       len([]rune(req.Text)),
	})
}

// handleResumeDraftLoad 再进来直接导入（无草稿也 200 + text 空——App 预填逻辑不分支）
func (s *Server) handleResumeDraftLoad(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var text, fp, updatedAt string
	err := s.Store.DB.QueryRow(`SELECT text, fingerprint, updated_at FROM resume_drafts WHERE account_id=?`, acc.ID).
		Scan(&text, &fp, &updatedAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "草稿读取失败")
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		text, fp, updatedAt = "", "", ""
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"text": text, "fingerprint": fp, "updated_at": updatedAt,
	})
}

// handleResumeUploadParse 文件上传解析（multipart；老入口保留兼容：App 先传文件拿 text/fingerprint）。
// r43b 起同路径 POST /api/resume/parse 由 handleResumeParse 统一分流（JSON=LLM 解析，multipart=本函数）。
func (s *Server) handleResumeUploadParse(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	// 8MB 上限（docx 实际 <1MB；防滥用兜底）
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "上传文件过大或格式不合法（上限 8MB）")
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少 file 字段")
		return
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(hdr.Filename))
	var text string
	switch ext {
	case ".docx":
		text, err = extractDocxText(file, hdr.Size)
		if err != nil {
			WriteErr(w, http.StatusUnprocessableEntity, CodeBadRequest, "DOCX 解析失败："+err.Error())
			return
		}
	case ".txt", ".md":
		raw, rerr := io.ReadAll(io.LimitReader(file, 4<<20))
		if rerr != nil {
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "文件读取失败")
			return
		}
		text = string(raw)
	default:
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "仅支持 DOCX/TXT/MD（PDF 请在 App 内直接解析）")
		return
	}
	text = strings.TrimSpace(text)
	if n := len([]rune(text)); n < 10 {
		WriteErr(w, http.StatusUnprocessableEntity, CodeBadRequest, "解析出的文本太短（扫描件/空文档？请粘贴文本）")
		return
	}
	ic := s.inputClamp()
	text = clampRunes(text, ic.resume)
	WriteJSON(w, http.StatusOK, map[string]any{
		"text":        text,
		"chars":       len([]rune(text)),
		"fingerprint": fingerprint(text),
	})
}

// extractDocxText 提取 .docx 正文文本：zip 内 word/document.xml 的 <w:t> 节点拼接（段间补换行）。
// size = 实际字节长（multipart 头的 hdr.Size——zip.NewReader 靠它定位中央目录，传虚大上限会 EOCD 查找失败）。
func extractDocxText(f io.ReaderAt, size int64) (string, error) {
	zr, err := zip.NewReader(f, size)
	if err != nil {
		return "", fmt.Errorf("不是合法的 docx（zip 打开失败）: %w", err)
	}
	var doc *zip.File
	for _, zf := range zr.File {
		if zf.Name == "word/document.xml" {
			doc = zf
			break
		}
	}
	if doc == nil {
		return "", errors.New("docx 内缺少 word/document.xml")
	}
	rc, err := doc.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()

	var sb strings.Builder
	dec := xml.NewDecoder(rc)
	inText := false
	inPara := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p": // w:p 段落
				inPara = true
			case "t": // w:t 文本节点
				inText = true
			}
		case xml.CharData:
			if inText {
				sb.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				if inPara {
					sb.WriteString("\n")
					inPara = false
				}
			}
		}
	}
	out := sb.String()
	out = strings.ReplaceAll(out, "\n\n\n", "\n\n")
	return strings.TrimSpace(out), nil
}
