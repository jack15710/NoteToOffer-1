// promo.go — r127 推广中心（邀请码 + 发帖领权益，人工审核制）。
//
// 设计要点：
//   - 权益流水 append-only（promo_grants），余额 = sum(grants)（后续接入扣减时再减消耗）。
//   - 邀请码一账号一个；被邀请码一账号终身只能使用一次（promo_codes.used_by 唯一）。
//   - 发帖领权益走人工审核：截图落盘 + 待审队列，管理员通过后才写流水。
//   - 幂等：同一 post_key（正文哈希/审核员填写）重复提交只发"增量"（增量由审核员判定）。
package httpapi

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pivotpath/server/internal/account"
)

const (
	promoRewardAlign     = 5
	promoRewardDirection = 5
	promoRewardCoach     = 10
)

func (s *Server) ensurePromoTables() {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS promo_codes(
			account_id TEXT PRIMARY KEY, code TEXT NOT NULL UNIQUE,
			created_at TEXT NOT NULL, used_by TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE IF NOT EXISTS promo_grants(
			id TEXT PRIMARY KEY, account_id TEXT NOT NULL, type TEXT NOT NULL,
			amount INTEGER NOT NULL, source TEXT NOT NULL, ref TEXT NOT NULL DEFAULT '',
			idempotency_key TEXT NOT NULL UNIQUE, created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS promo_claims(
			id TEXT PRIMARY KEY, account_id TEXT NOT NULL, platform TEXT NOT NULL,
			post_key TEXT NOT NULL DEFAULT '', images TEXT NOT NULL DEFAULT '[]', ocr_text TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending', note TEXT NOT NULL DEFAULT '',
			granted_json TEXT NOT NULL DEFAULT '{}', reviewed_by TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL, reviewed_at TEXT NOT NULL DEFAULT '')`,
		// 兼容旧库：ocr_text 后加列（已存在则忽略错误）。
		`ALTER TABLE promo_claims ADD COLUMN ocr_text TEXT NOT NULL DEFAULT ''`,
		`CREATE INDEX IF NOT EXISTS idx_promo_claims_status ON promo_claims(status, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_promo_grants_account ON promo_grants(account_id)`,
	}
	for _, q := range stmts {
		if _, err := s.Store.DB.Exec(q); err != nil {
			log.Printf("[promo] ensure table failed: %v", err)
		}
	}
}

func promoRandCode(n int) string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, n)
	for i := range b {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			b[i] = alphabet[0]
			continue
		}
		b[i] = alphabet[v.Int64()]
	}
	return string(b)
}

// promoEnsureCode 返回账号的邀请码，不存在则生成。
func (s *Server) promoEnsureCode(accountID string) (string, error) {
	var code string
	err := s.Store.DB.QueryRow(`SELECT code FROM promo_codes WHERE account_id=?`, accountID).Scan(&code)
	if err == nil {
		return code, nil
	}
	if err != sql.ErrNoRows {
		return "", err
	}
	for i := 0; i < 5; i++ {
		c := promoRandCode(6)
		_, err = s.Store.DB.Exec(`INSERT INTO promo_codes(account_id,code,created_at) VALUES(?,?,?)`,
			accountID, c, time.Now().UTC().Format(time.RFC3339))
		if err == nil {
			return c, nil
		}
	}
	return "", fmt.Errorf("code generation failed")
}

func (s *Server) promoBalance(accountID string) map[string]int {
	out := map[string]int{"align": 0, "direction": 0, "coach": 0}
	rows, err := s.Store.DB.Query(`SELECT type, COALESCE(SUM(amount),0) FROM promo_grants WHERE account_id=? GROUP BY type`, accountID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		var n int
		if rows.Scan(&t, &n) == nil {
			out[t] = n
		}
	}
	return out
}

// grantSignupAlign 新账号注册赠送 1 次快速对齐（幂等：signup:align:<account_id>）。
// 注册/设备直连可能早于 promo 页面首次访问，所以这里必须先 ensure 表存在。
func (s *Server) grantSignupAlign(accountID string) {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return
	}
	s.ensurePromoTables()
	s.promoGrant(accountID, "align", 1, "signup", "", "signup:align:"+accountID)
}

// promoGrant 写一条权益流水（幂等键冲突则忽略）。
func (s *Server) promoGrant(accountID, typ string, amount int, source, ref, idem string) bool {
	if amount == 0 {
		return false
	}
	_, err := s.Store.DB.Exec(`INSERT INTO promo_grants(id,account_id,type,amount,source,ref,idempotency_key,created_at)
		VALUES(?,?,?,?,?,?,?,?)`,
		"pg_"+promoRandCode(12), accountID, typ, amount, source, ref, idem,
		time.Now().UTC().Format(time.RFC3339))
	return err == nil
}

// handlePromoMe GET /api/promo/me
func (s *Server) handlePromoMe(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	s.ensurePromoTables()
	code, err := s.promoEnsureCode(acc.ID)
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "邀请码生成失败")
		return
	}
	grants := []map[string]any{}
	rows, _ := s.Store.DB.Query(`SELECT type,amount,source,created_at FROM promo_grants WHERE account_id=? ORDER BY created_at DESC LIMIT 50`, acc.ID)
	if rows != nil {
		defer rows.Close()
		for rows.Next() {
			var typ, src, at string
			var amt int
			if rows.Scan(&typ, &amt, &src, &at) == nil {
				grants = append(grants, map[string]any{"type": typ, "amount": amt, "source": src, "created_at": at})
			}
		}
	}
	var pending int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(1) FROM promo_claims WHERE account_id=? AND status='pending'`, acc.ID).Scan(&pending)
	var used int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(1) FROM promo_codes WHERE used_by=?`, acc.ID).Scan(&used)
	WriteJSON(w, http.StatusOK, map[string]any{
		"invite_code": code, "credits": s.promoBalance(acc.ID),
		"grants": grants, "codes_used": used, "pending_claims": pending,
	})
}

// handlePromoRedeem POST /api/promo/code/redeem {"code":"ABC123"}
func (s *Server) handlePromoRedeem(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	s.ensurePromoTables()
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	code := strings.ToUpper(strings.TrimSpace(req.Code))
	if code == "" {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请填写邀请码")
		return
	}
	var owner string
	if err := s.Store.DB.QueryRow(`SELECT account_id FROM promo_codes WHERE code=?`, code).Scan(&owner); err != nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "邀请码不存在")
		return
	}
	if owner == acc.ID {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "不能使用自己的邀请码")
		return
	}
	var already int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(1) FROM promo_codes WHERE used_by=?`, acc.ID).Scan(&already)
	if already > 0 {
		WriteErr(w, http.StatusConflict, CodeValidationFailed, "每个账号只能使用一次邀请码")
		return
	}
	if _, err := s.Store.DB.Exec(`UPDATE promo_codes SET used_by=? WHERE code=? AND used_by=''`, acc.ID, code); err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "邀请码使用失败")
		return
	}
	s.promoGrant(acc.ID, "align", promoRewardAlign, "invite_download", code, "redeem:"+acc.ID)
	s.promoGrant(acc.ID, "direction", promoRewardDirection, "invite_download", code, "redeem_dir:"+acc.ID)
	s.promoGrant(acc.ID, "coach", promoRewardCoach, "invite_download", code, "redeem_coach:"+acc.ID)
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "granted": map[string]int{
		"align": promoRewardAlign, "direction": promoRewardDirection, "coach": promoRewardCoach}})
}

// handlePromoClaim POST /api/promo/claim/post (multipart: images[], platform, note)
func (s *Server) handlePromoClaim(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	// 入口层（ACA ingress）硬限制 64KB；这里留 4KB 余量，避免请求被截断后只得到模糊的 multipart 错误。
	if r.ContentLength > 60<<10 {
		WriteErr(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "截图过大（上限 60KB），请压缩后重试")
		return
	}
	s.ensurePromoTables()
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "上传失败：请确认图片已压缩到 60KB 以内")
		return
	}
	platform := strings.TrimSpace(r.FormValue("platform"))
	if platform == "" {
		platform = "other"
	}
	note := strings.TrimSpace(r.FormValue("note"))
	files := r.MultipartForm.File["images"]
	if len(files) == 0 {
		files = r.MultipartForm.File["images[]"] // 客户端按 images[] 命名
	}
	if len(files) == 0 {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请至少上传 1 张截图")
		return
	}
	if len(files) > 6 {
		files = files[:6]
	}
	id := "pc_" + promoRandCode(12)
	dir := filepath.Join("data", "promo-claims", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "截图保存失败")
		return
	}
	saved := []string{}
	for i, fh := range files {
		src, err := fh.Open()
		if err != nil {
			continue
		}
		dst := filepath.Join(dir, fmt.Sprintf("%d_%s", i, filepath.Base(fh.Filename)))
		out, err := os.Create(dst)
		if err == nil {
			_, _ = io.Copy(out, src)
			_ = out.Close()
			saved = append(saved, dst)
		}
		_ = src.Close()
	}
	if len(saved) == 0 {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "截图保存失败")
		return
	}
	// r127：自建 OCR（失败/未安装则留空，claim 保持 pending 走人工审核）。
	ocrText, autoApproved := "", false
	if promoOCRAvailable() {
		ocrText = promoOCRPostText(saved)
		autoApproved = promoPostLooksValid(ocrText)
	}
	images, _ := json.Marshal(saved)
	status := "pending"
	if autoApproved {
		status = "pending" // 自动发放仍走人工确认，OCR 只做预审，避免误判
	}
	_, err := s.Store.DB.Exec(`INSERT INTO promo_claims(id,account_id,platform,images,ocr_text,status,note,created_at)
		VALUES(?,?,?,?,?,?,?,?)`,
		id, acc.ID, platform, string(images), ocrText, status, note, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "提交失败")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "status": "queued", "claim_id": id})
}

// handlePromoClaimsAdmin GET /api/admin/promo/claims?status=pending
func (s *Server) handlePromoClaimsAdmin(w http.ResponseWriter, r *http.Request) {
	s.ensurePromoTables()
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status == "" {
		status = "pending"
	}
	rows, err := s.Store.DB.Query(`SELECT id,account_id,platform,images,status,note,created_at FROM promo_claims
		WHERE status=? ORDER BY created_at ASC LIMIT 200`, status)
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "查询失败")
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, acct, plat, images, st, note, at string
		if rows.Scan(&id, &acct, &plat, &images, &st, &note, &at) == nil {
			out = append(out, map[string]any{"id": id, "account_id": acct, "platform": plat,
				"images": images, "status": st, "note": note, "created_at": at})
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"claims": out})
}

// handlePromoClaimReview POST /api/admin/promo/claims/{id}/review {"approve":true,"align":5,"direction":5,"coach":10,"post_key":""}
func (s *Server) handlePromoClaimReview(w http.ResponseWriter, r *http.Request) {
	s.ensurePromoTables()
	id := r.PathValue("id")
	var req struct {
		Approve   bool   `json:"approve"`
		Align     int    `json:"align"`
		Direction int    `json:"direction"`
		Coach     int    `json:"coach"`
		PostKey   string `json:"post_key"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	var acct, status string
	if err := s.Store.DB.QueryRow(`SELECT account_id,status FROM promo_claims WHERE id=?`, id).Scan(&acct, &status); err != nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "记录不存在")
		return
	}
	if status != "pending" {
		WriteErr(w, http.StatusConflict, CodeValidationFailed, "该记录已处理")
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if !req.Approve {
		_, _ = s.Store.DB.Exec(`UPDATE promo_claims SET status='rejected',reviewed_by='admin',reviewed_at=? WHERE id=?`, now, id)
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "status": "rejected"})
		return
	}
	granted := map[string]int{"align": req.Align, "direction": req.Direction, "coach": req.Coach}
	for typ, amt := range granted {
		s.promoGrant(acct, typ, amt, "post", id, "claim:"+id+":"+typ)
	}
	gj, _ := json.Marshal(granted)
	_, _ = s.Store.DB.Exec(`UPDATE promo_claims SET status='approved',granted_json=?,post_key=?,reviewed_by='admin',reviewed_at=? WHERE id=?`,
		string(gj), strings.TrimSpace(req.PostKey), now, id)
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "status": "approved", "granted": granted})
}
