// verify.go — 学生身份验证（分级）。
//
// 为什么需要：
//   - 学生价（$14.99/季 vs 职场 $69/年）与非学生存在套利空间；
//   - 学校 Console 的 cohort 聚合只能是「已验证在册学生」，否则数据不可信；
//   - 但 Free 功能不拦（低摩擦是产品原则）：未验证也能用，只是不享折扣、不进聚合。
//
// 方案（MVP，不接第三方）：学校域名邮箱验证码。
//   - 只接受 .edu（美国）/ .edu.cn（中国合作校）或已登记 schools.domain；
//   - 拒绝公共邮箱（gmail/qq/163/outlook/icloud…）；
//   - 6 位验证码，10 分钟有效，最多 5 次尝试，确认后写 verification_level=1；
//   - 邮件通道未接时，验证码只写服务端日志，并在响应里带 debug_code（仅 dev 环境变量开启时）。
package student

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// VerificationStatus 学生验证状态。
type VerificationStatus struct {
	Level         int    `json:"level"` // 0 未验证 / 1 邮箱域名已验证 / 2 人工复核（预留）
	VerifiedEmail string `json:"verified_email"`
	VerifiedAt    string `json:"verified_at"`
	Required      bool   `json:"discount_required"` // 是否必须验证才能享学生价（配置中心 key）
	Note          string `json:"note"`
}

var publicMailDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true, "qq.com": true, "163.com": true, "126.com": true,
	"outlook.com": true, "hotmail.com": true, "icloud.com": true, "me.com": true, "yahoo.com": true,
	"foxmail.com": true, "sina.com": true, "proton.me": true, "protonmail.com": true,
}

var emailShapeRe = regexp.MustCompile(`^[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}$`)

// normalizeEmail 小写去空白。
func normalizeEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// validStudentDomain 判定是否学生邮箱域名。
func (s *Service) validStudentDomain(email string) (domain string, ok bool, reason string) {
	i := strings.LastIndex(email, "@")
	if i <= 0 {
		return "", false, "邮箱格式不合法"
	}
	domain = email[i+1:]
	if publicMailDomains[domain] {
		return domain, false, "公共邮箱不能用于学生验证（请用学校邮箱）"
	}
	if strings.HasSuffix(domain, ".edu") || strings.HasSuffix(domain, ".edu.cn") {
		return domain, true, ""
	}
	// 已登记学校域名（schools.domain，允许子域）
	rows, err := s.DB.Query(`SELECT domain FROM schools WHERE domain <> ''`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var d string
			if rows.Scan(&d) == nil {
				d = strings.ToLower(strings.TrimSpace(d))
				if d != "" && (domain == d || strings.HasSuffix(domain, "."+d)) {
					return domain, true, ""
				}
			}
		}
	}
	return domain, false, "只接受 .edu / .edu.cn 或已登记的学校邮箱"
}

// StartVerification 发送验证码。
func (s *Service) StartVerification(accountID, rawEmail string) (map[string]any, error) {
	email := normalizeEmail(rawEmail)
	if !emailShapeRe.MatchString(email) {
		return nil, Err(CodeBadRequest, "邮箱格式不合法")
	}
	domain, ok, reason := s.validStudentDomain(email)
	if !ok {
		return nil, Err(CodeBadRequest, reason)
	}
	code := randomCode()
	sum := sha256.Sum256([]byte(accountID + "|" + email + "|" + code))
	now := time.Now().UTC()
	id := NewID("sv_")
	if _, err := s.DB.Exec(`INSERT INTO student_verifications
		(id,account_id,email,domain,code_hash,expires_at,attempts,status,created_at)
		VALUES(?,?,?,?,?,?,0,'pending',?)`,
		id, accountID, email, domain, hex.EncodeToString(sum[:]),
		now.Add(10*time.Minute).Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		return nil, err
	}
	s.Track(accountID, s.schoolOf(accountID), "student_verify_started", map[string]any{"domain": domain})
	// 发码：配了邮件通道就真发；没配就写日志（开发/演示）
	sent := false
	if s.Mailer != nil {
		body := fmt.Sprintf("你的学生身份验证码是 %s，10 分钟内有效。若非本人操作请忽略。", code)
		if err := s.Mailer(email, "NotetoOffer 学生身份验证", body); err == nil {
			sent = true
		} else if s.Logger != nil {
			s.Logger("verify mail failed: " + err.Error())
		}
	}
	if !sent {
		fmt.Printf("[verify] to=%s code=%s (邮件通道未配置，仅日志)\n", email, code)
	}
	out := map[string]any{
		"verification_id": id, "email": email, "domain": domain, "expires_in_seconds": 600,
		"delivery": "log", "note": "验证码已生成（当前未接邮件通道，验证码写入服务端日志）",
	}
	// 开发便利：STUDENT_VERIFY_DEV=1 时把 code 回给客户端，便于本地/自动化联调（生产禁止）。
	if s.DevVerifyCode && !sent {
		out["debug_code"] = code
		out["note"] = "开发模式：debug_code 直接返回（生产必须关闭 STUDENT_VERIFY_DEV）"
	}
	return out, nil
}

// ConfirmVerification 校验验证码并升级等级。
func (s *Service) ConfirmVerification(accountID, rawEmail, code string) (*VerificationStatus, error) {
	email := normalizeEmail(rawEmail)
	code = strings.TrimSpace(code)
	if email == "" || code == "" {
		return nil, Err(CodeBadRequest, "email 与 code 必填")
	}
	var id, hash, expires, status string
	var attempts int
	err := s.DB.QueryRow(`SELECT id,code_hash,expires_at,attempts,status FROM student_verifications
		WHERE account_id=? AND email=? ORDER BY rowid DESC LIMIT 1`, accountID, email).
		Scan(&id, &hash, &expires, &attempts, &status)
	if err != nil {
		return nil, Err(CodeNotFound, "请先发送验证码")
	}
	if status == "confirmed" {
		return s.VerificationInfo(accountID), nil
	}
	if attempts >= 5 {
		return nil, Err(CodeBadRequest, "尝试次数过多，请重新发送验证码")
	}
	exp, _ := time.Parse(time.RFC3339, expires)
	if time.Now().UTC().After(exp) {
		return nil, Err(CodeBadRequest, "验证码已过期，请重新发送")
	}
	sum := sha256.Sum256([]byte(accountID + "|" + email + "|" + code))
	if hex.EncodeToString(sum[:]) != hash {
		_, _ = s.DB.Exec(`UPDATE student_verifications SET attempts=attempts+1 WHERE id=?`, id)
		return nil, Err(CodeBadRequest, "验证码不正确")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE student_verifications SET status='confirmed' WHERE id=?`, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE student_profiles SET verification_level=1, verified_email=?, verified_at=?, updated_at=?
		WHERE account_id=?`, email, now, now, accountID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.Track(accountID, s.schoolOf(accountID), "student_verified", map[string]any{"level": 1, "domain": email[strings.LastIndex(email, "@")+1:]})
	return s.VerificationInfo(accountID), nil
}

// VerificationInfo 读取验证状态。
func (s *Service) VerificationInfo(accountID string) *VerificationStatus {
	st := &VerificationStatus{Level: 0, Note: "未验证：可用 Free 全部功能；学生折扣与学校聚合需要验证"}
	var level int
	var email, at string
	if err := s.DB.QueryRow(`SELECT verification_level, verified_email, verified_at FROM student_profiles WHERE account_id=?`,
		accountID).Scan(&level, &email, &at); err == nil {
		st.Level, st.VerifiedEmail, st.VerifiedAt = level, email, at
	}
	st.Required = s.ParamBool("student.verify.required_for_discount")
	if st.Level >= 1 {
		st.Note = "已验证学生身份（学校邮箱）；可享学生价并进入学校聚合"
	}
	return st
}

// ParamBool 布尔配置（配置中心）。
func (s *Service) ParamBool(key string) bool {
	switch v := s.Param(key).(type) {
	case bool:
		return v
	case string:
		return v == "1" || strings.EqualFold(v, "true")
	case float64:
		return v != 0
	}
	return false
}

func randomCode() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	n := int(b[0])<<16 | int(b[1])<<8 | int(b[2])
	return fmt.Sprintf("%06d", n%1000000)
}
