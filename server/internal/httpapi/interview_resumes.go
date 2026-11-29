// interview_resumes.go — r72 面试简历解耦：粘贴/上传 → 现有解析 → resume_history。
//
// 契约：POST /api/interview/resumes（JSON {text,position,direction_id} 或 multipart file+字段）
// 返回 {history_id, source, chars}；source=interview_paste | interview_upload，仅用于展示。
package httpapi

import (
	"bytes"
	"compress/zlib"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"pivotpath/server/internal/account"
)

func (s *Server) routesInterviewResumes() {
	s.mux.HandleFunc("POST /api/interview/resumes", s.requireAuth(s.handleInterviewResumeUpload))
}

func (s *Server) handleInterviewResumeUpload(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var text, fileName, source, position, directionID string
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(contentType, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "上传文件过大或格式不合法（上限 8MB）")
			return
		}
		position = strings.TrimSpace(r.FormValue("position"))
		directionID = strings.TrimSpace(r.FormValue("direction_id"))
		file, hdr, err := r.FormFile("file")
		if err != nil {
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少 file 字段")
			return
		}
		defer file.Close()
		fileName = hdr.Filename
		ext := strings.ToLower(filepath.Ext(fileName))
		switch ext {
		case ".docx":
			text, err = extractDocxText(file, hdr.Size)
		case ".pdf":
			text, err = extractPDFText(file)
		case ".txt", ".md":
			raw, rerr := io.ReadAll(io.LimitReader(file, 4<<20))
			if rerr != nil {
				err = rerr
			} else {
				text = string(raw)
			}
		default:
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "仅支持 PDF/DOCX/TXT/MD")
			return
		}
		if err != nil {
			WriteErr(w, http.StatusUnprocessableEntity, CodeValidationFailed, "文件解析失败："+err.Error())
			return
		}
		source = "interview_upload"
	} else {
		var req struct {
			Text        string `json:"text"`
			Position    string `json:"position"`
			DirectionID string `json:"direction_id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
			return
		}
		text, position, directionID = req.Text, strings.TrimSpace(req.Position), strings.TrimSpace(req.DirectionID)
		source = "interview_paste"
	}
	text = strings.TrimSpace(text)
	if n := len([]rune(text)); n < 50 {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "简历太短（≥50 字）")
		return
	}
	if position == "" || directionID == "" {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请填写目标岗位与方向（position / direction_id）")
		return
	}
	if s.Resume == nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "简历解析服务不可用")
		return
	}
	// 方向必须属于本账号且 active。
	var n int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(1) FROM directions WHERE id=? AND account_id=? AND status='active'`, directionID, acc.ID).Scan(&n)
	if n == 0 {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "方向不存在或已停用")
		return
	}
	snap, err := s.Resume.CreateSnapshot(acc.ID, source, fileName, text)
	if err != nil {
		WriteErr(w, http.StatusUnprocessableEntity, CodeValidationFailed, "简历解析失败："+err.Error())
		return
	}
	// CreateSnapshot 已落 resume_history(source=upload)；改成面试来源并补岗位/方向。
	if _, err := s.Store.DB.Exec(`UPDATE resume_history SET source=?, position=?, direction_id=? WHERE id=? AND account_id=?`,
		source, position, directionID, snap.SourceHistoryID, acc.ID); err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "简历版本保存失败")
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"history_id": snap.SourceHistoryID, "source": source,
		"chars": len([]rune(text)), "position": position, "direction_id": directionID,
	})
}

// extractPDFText 轻量 PDF 文本提取（FlateDecode 流 + Tj/TJ 文本操作符；扫描件无文本会返回空）。
// 说明：只服务面试上传，不追求完整 PDF 规范覆盖；无第三方依赖。
func extractPDFText(r io.Reader) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(r, 8<<20))
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, chunk := range pdfStreams(raw) {
		out.WriteString(pdfTextOf(chunk))
		out.WriteString("\n")
	}
	text := strings.TrimSpace(out.String())
	if text == "" {
		return "", fmt.Errorf("PDF 中没有可提取文本（可能是扫描件，请粘贴文本）")
	}
	return text, nil
}

func pdfStreams(raw []byte) [][]byte {
	var out [][]byte
	for {
		i := bytes.Index(raw, []byte("stream"))
		if i < 0 {
			break
		}
		i += len("stream")
		for i < len(raw) && (raw[i] == '\r' || raw[i] == '\n') {
			i++
		}
		j := bytes.Index(raw[i:], []byte("endstream"))
		if j < 0 {
			break
		}
		data := bytes.TrimSpace(raw[i : i+j])
		if len(data) > 2 {
			if zr, err := zlib.NewReader(bytes.NewReader(data)); err == nil {
				if dec, derr := io.ReadAll(io.LimitReader(zr, 8<<20)); derr == nil {
					data = dec
				}
				_ = zr.Close()
			}
			out = append(out, data)
		}
		raw = raw[i+j+len("endstream"):]
	}
	return out
}

func pdfTextOf(data []byte) string {
	var out strings.Builder
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '(':
			str, next := pdfLiteral(data, i+1)
			out.WriteString(str)
			i = next - 1
		case '<':
			// 十六进制字符串 <...>（跳过字典 <<）。
			if i+1 < len(data) && data[i+1] == '<' {
				continue
			}
			end := bytes.IndexByte(data[i+1:], '>')
			if end > 0 {
				hexStr := strings.Map(func(r rune) rune {
					if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
						return r
					}
					return -1
				}, string(data[i+1:i+1+end]))
				if len(hexStr)%2 == 1 {
					hexStr += "0"
				}
				var sb strings.Builder
				for k := 0; k+1 < len(hexStr); k += 2 {
					var b int
					_, _ = fmt.Sscanf(hexStr[k:k+2], "%x", &b)
					sb.WriteByte(byte(b))
				}
				out.WriteString(sb.String())
				i += end + 1
			}
		case '\n', '\r':
			out.WriteByte('\n')
		}
	}
	return strings.Join(strings.Fields(out.String()), " ")
}

func pdfLiteral(data []byte, start int) (string, int) {
	var b strings.Builder
	depth := 1
	for i := start; i < len(data); i++ {
		c := data[i]
		if c == '\\' && i+1 < len(data) {
			i++
			switch data[i] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(data[i])
			}
			continue
		}
		if c == '(' {
			depth++
		}
		if c == ')' {
			depth--
			if depth == 0 {
				return b.String(), i + 1
			}
		}
		b.WriteByte(c)
	}
	return b.String(), len(data)
}
