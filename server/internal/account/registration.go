// registration.go — r70 注册闭环：先验证邮箱 → 再设用户名 + 强密码。
//
// 口径（用户拍板）：
//   - 验证码 6 位数字、10 分钟有效、错 5 次作废、同一码只能用一次；
//   - 发码 60 秒/邮箱限频（单 IP 每小时 20 次在 httpapi 层）；
//   - 用户名唯一、lower、3-24、字母数字下划线；邮箱唯一性大小写不敏感；
//   - 注册/绑定都必须先通过邮箱验证码；绑定保留原 account_id 与全部数据（设备账号原地升级）；
//   - 未验证账号可登录浏览，但业务接口（评审/生成/导出）由 httpapi 层拒绝。
package account

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"math/big"
	"regexp"
	"strings"
	"time"
)

const (
	// EmailCodeTTL 验证码有效期（秒）。
	EmailCodeTTL = 600
	// EmailCodeResend 同邮箱重发间隔。
	EmailCodeResend = 60 * time.Second
	// EmailCodeMaxAttempts 错几次作废。
	EmailCodeMaxAttempts = 5

	PurposeRegister = "register"
	PurposeBind     = "bind"
)

// 用户名：3-24 位，字母/数字/下划线（存库前统一 lower）。
var usernameRe = regexp.MustCompile(`^[a-z0-9_]{3,24}$`)

// NormalizeUsername 归一小写去空白。
func NormalizeUsername(u string) string { return strings.ToLower(strings.TrimSpace(u)) }

// ValidateUsername 用户名规则。
func ValidateUsername(u string) bool { return usernameRe.MatchString(NormalizeUsername(u)) }

// normalizeEmailLower 邮箱小写去空白。
func normalizeEmailLower(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// EmailCodeResult 发码结果（Code 仅服务端记录/测试用，绝不下发客户端）。
type EmailCodeResult struct {
	Code      string
	ExpiresIn int
	Sent      bool
	Delivery  string // resend | log | error
}

// IssueEmailCode 生成并发送/记录验证码。
// sender 为 nil 表示邮件通道未配置（写日志，开发可用）；发送失败只降级为 Delivery=error。
func (s *Service) IssueEmailCode(rawEmail, purpose string, sender func(to, subject, body string) error, now time.Time) (EmailCodeResult, error) {
	email := normalizeEmailLower(rawEmail)
	purpose = strings.ToLower(strings.TrimSpace(purpose))
	if !ValidateEmail(email) {
		return EmailCodeResult{}, errBad("EMAIL_INVALID", "邮箱格式不正确")
	}
	if purpose != PurposeRegister && purpose != PurposeBind {
		return EmailCodeResult{}, errBad("BAD_REQUEST", "purpose 只支持 register / bind")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	// 60 秒/邮箱限频（跨 purpose）。
	var lastCreated string
	err := s.DB.QueryRow(`SELECT created_at FROM email_verifications WHERE email=? ORDER BY created_at DESC LIMIT 1`, email).Scan(&lastCreated)
	if err == nil {
		if t, perr := time.Parse(time.RFC3339, lastCreated); perr == nil && now.Sub(t) < EmailCodeResend {
			return EmailCodeResult{}, errBad("RATE_LIMITED", "验证码发送太频繁，请 60 秒后再试")
		}
	}
	code, gerr := randomCode6()
	if gerr != nil {
		return EmailCodeResult{}, errBad("INTERNAL", "验证码生成失败")
	}
	hash := emailCodeHash(email, purpose, code)
	expires := now.Add(time.Duration(EmailCodeTTL) * time.Second).Format(time.RFC3339)
	if _, uerr := s.DB.Exec(`INSERT INTO email_verifications(email,code_hash,purpose,expires_at,attempts,created_at,consumed_at)
		VALUES(?,?,?,?,0,?,'')
		ON CONFLICT(email,purpose) DO UPDATE SET code_hash=excluded.code_hash, expires_at=excluded.expires_at,
			attempts=0, created_at=excluded.created_at, consumed_at=''`,
		email, hash, purpose, expires, now.Format(time.RFC3339)); uerr != nil {
		return EmailCodeResult{}, errBad("INTERNAL", uerr.Error())
	}
	res := EmailCodeResult{Code: code, ExpiresIn: EmailCodeTTL, Delivery: "log"}
	subject := "NoteToOffer 邮箱验证码"
	action := "完成注册"
	if purpose == PurposeBind {
		action = "绑定邮箱"
	}
	body := fmt.Sprintf("你的验证码是 %s，10 分钟内有效，用于%s。若非本人操作请忽略。", code, action)
	if sender != nil {
		if serr := sender(email, subject, body); serr == nil {
			res.Sent, res.Delivery = true, "resend"
		} else {
			res.Delivery = "error"
			log.Printf("[auth] 验证码邮件发送失败 to=%s purpose=%s: %v", email, purpose, serr)
		}
	}
	if sender == nil {
		// 未配置邮件通道：验证码写服务端日志（开发联调可用；生产日志访问受控）。
		log.Printf("[auth] email verification code to=%s purpose=%s code=%s (delivery=log)", email, purpose, code)
	}
	return res, nil
}

// ConsumeEmailCode 校验并消费验证码（同一码只能用一次）。
// 错误码：CODE_INVALID（不存在/已用/错太多次/不匹配）、CODE_EXPIRED（过期）。
func (s *Service) ConsumeEmailCode(rawEmail, purpose, code string, now time.Time) error {
	email := normalizeEmailLower(rawEmail)
	purpose = strings.ToLower(strings.TrimSpace(purpose))
	code = strings.TrimSpace(code)
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if email == "" || code == "" {
		return errBad("CODE_INVALID", "验证码不正确")
	}
	var hash, expires, consumed string
	var attempts int
	err := s.DB.QueryRow(`SELECT code_hash,expires_at,attempts,COALESCE(consumed_at,'') FROM email_verifications
		WHERE email=? AND purpose=?`, email, purpose).Scan(&hash, &expires, &attempts, &consumed)
	if err == sql.ErrNoRows {
		return errBad("CODE_INVALID", "验证码不正确或已失效，请重新发送")
	}
	if err != nil {
		return errBad("INTERNAL", err.Error())
	}
	if consumed != "" || attempts >= EmailCodeMaxAttempts {
		return errBad("CODE_INVALID", "验证码已失效，请重新发送")
	}
	exp, perr := time.Parse(time.RFC3339, expires)
	if perr == nil && now.After(exp) {
		return errBad("CODE_EXPIRED", "验证码已过期，请重新发送")
	}
	want := emailCodeHash(email, purpose, code)
	if subtle.ConstantTimeCompare([]byte(hash), []byte(want)) != 1 {
		attempts++
		if attempts >= EmailCodeMaxAttempts {
			// 错满 5 次作废：写 consumed_at，后续一律 CODE_INVALID。
			_, _ = s.DB.Exec(`UPDATE email_verifications SET attempts=?, consumed_at=? WHERE email=? AND purpose=?`,
				attempts, now.Format(time.RFC3339), email, purpose)
			return errBad("CODE_INVALID", "验证码错误次数过多，请重新发送")
		}
		_, _ = s.DB.Exec(`UPDATE email_verifications SET attempts=? WHERE email=? AND purpose=?`, attempts, email, purpose)
		return errBad("CODE_INVALID", "验证码不正确")
	}
	// 单次使用：条件更新占位，防并发重复消费。
	res, uerr := s.DB.Exec(`UPDATE email_verifications SET consumed_at=? WHERE email=? AND purpose=? AND COALESCE(consumed_at,'')=''`,
		now.Format(time.RFC3339), email, purpose)
	if uerr != nil {
		return errBad("INTERNAL", uerr.Error())
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errBad("CODE_INVALID", "验证码已失效，请重新发送")
	}
	return nil
}

// UsernameAvailable 用户名可用性（前端实时提示）。
// reason: "" 可用；invalid 格式不合法；taken 已被占用。
func (s *Service) UsernameAvailable(raw string) (bool, string) {
	u := NormalizeUsername(raw)
	if !ValidateUsername(u) {
		return false, "invalid"
	}
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM accounts WHERE lower(username)=? AND deleted_at IS NULL`, u).Scan(&n)
	if n > 0 {
		return false, "taken"
	}
	return true, ""
}

// IssueTokens 给已登录/刚升级的账号签发新的 token 对（绑定成功后客户端无缝续用）。
func (s *Service) IssueTokens(accountID, device string) (*TokenPair, error) {
	pair, err := s.issuePairTx(accountID, device)
	if err != nil {
		return nil, errBad("INTERNAL", err.Error())
	}
	return pair, nil
}

// RegisterWithCode 邮箱验证码 + 用户名 + 强密码 → 新账号（201 语义由 httpapi 层给）。
func (s *Service) RegisterWithCode(rawEmail, code, username, password, device string) (*Account, *TokenPair, error) {
	email := normalizeEmailLower(rawEmail)
	username = NormalizeUsername(username)
	if !ValidateEmail(email) {
		return nil, nil, errBad("EMAIL_INVALID", "邮箱格式不正确")
	}
	if !ValidateUsername(username) {
		return nil, nil, errBad("USERNAME_INVALID", "用户名 3-24 位，只能包含字母、数字和下划线")
	}
	if !ValidatePassword(password) {
		return nil, nil, errBad("PASSWORD_WEAK", "密码至少 8 位，且需同时包含大写字母、小写字母和数字")
	}
	if s.emailTaken(email, "") {
		return nil, nil, errBad("EMAIL_TAKEN", "这个邮箱已被注册，请直接登录")
	}
	if s.usernameTaken(username, "") {
		return nil, nil, errBad("USERNAME_TAKEN", "这个用户名已被占用，换一个试试")
	}
	if err := s.ConsumeEmailCode(email, PurposeRegister, code, time.Now().UTC()); err != nil {
		return nil, nil, err
	}
	hash, herr := HashPassword(password)
	if herr != nil {
		return nil, nil, errBad("INTERNAL", "密码处理失败")
	}
	id, ierr := newID("acct")
	if ierr != nil {
		return nil, nil, errBad("INTERNAL", "ID 生成失败")
	}
	now := time.Now().UTC()
	tx, terr := s.DB.Begin()
	if terr != nil {
		return nil, nil, errBad("INTERNAL", terr.Error())
	}
	defer tx.Rollback()
	if _, xerr := tx.Exec(`INSERT INTO accounts(id,email,pass_hash,username,email_verified_at,display_name,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?)`,
		id, email, hash, username, now.Format(time.RFC3339), emailName(email),
		now.Format(time.RFC3339), now.Format(time.RFC3339)); xerr != nil {
		return nil, nil, mapAccountUniqueErr(xerr)
	}
	pair, perr := issuePair(tx, id, device, now)
	if perr != nil {
		return nil, nil, errBad("INTERNAL", perr.Error())
	}
	if cerr := tx.Commit(); cerr != nil {
		return nil, nil, errBad("INTERNAL", cerr.Error())
	}
	acc := &Account{ID: id, Email: email, PassHash: hash, Username: username,
		EmailVerifiedAt: now.Format(time.RFC3339), DisplayName: emailName(email), CreatedAt: now, UpdatedAt: now}
	return acc, pair, nil
}

// BindWithCode 绑定邮箱（设备账号原地升级为正式账号）：
// 保留原 account_id 与全部资产，写入用户名/密码/邮箱验证时间，并签发新 token 对。
func (s *Service) BindWithCode(accountID, rawEmail, code, username, password, device string) (*Account, *TokenPair, error) {
	email := normalizeEmailLower(rawEmail)
	username = NormalizeUsername(username)
	if !ValidateEmail(email) {
		return nil, nil, errBad("EMAIL_INVALID", "邮箱格式不正确")
	}
	if !ValidateUsername(username) {
		return nil, nil, errBad("USERNAME_INVALID", "用户名 3-24 位，只能包含字母、数字和下划线")
	}
	if !ValidatePassword(password) {
		return nil, nil, errBad("PASSWORD_WEAK", "密码至少 8 位，且需同时包含大写字母、小写字母和数字")
	}
	acc, ferr := s.findByID(accountID)
	if ferr != nil {
		return nil, nil, errBad("UNAUTHORIZED", "请先登录")
	}
	// 已有密码的正式账号不允许再走绑定（改邮箱不在本轮范围）；设备/SIWA 账号可升级。
	if strings.TrimSpace(acc.PassHash) != "" {
		return nil, nil, errBad("ALREADY_BOUND", "当前账号已绑定邮箱，无需重复绑定")
	}
	if s.emailTaken(email, accountID) {
		return nil, nil, errBad("EMAIL_TAKEN", "这个邮箱已被别的账号使用")
	}
	if s.usernameTaken(username, accountID) {
		return nil, nil, errBad("USERNAME_TAKEN", "这个用户名已被占用，换一个试试")
	}
	if err := s.ConsumeEmailCode(email, PurposeBind, code, time.Now().UTC()); err != nil {
		return nil, nil, err
	}
	hash, herr := HashPassword(password)
	if herr != nil {
		return nil, nil, errBad("INTERNAL", "密码处理失败")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	// display_name 只在还是设备号默认值时替换为邮箱名；用户自定义名保留。
	if _, xerr := s.DB.Exec(`UPDATE accounts SET email=?, pass_hash=?, username=?, email_verified_at=?,
		display_name=CASE WHEN display_name IN ('本机用户','') THEN ? ELSE display_name END, updated_at=? WHERE id=?`,
		email, hash, username, now, emailName(email), now, accountID); xerr != nil {
		return nil, nil, mapAccountUniqueErr(xerr)
	}
	updated, ferr := s.findByID(accountID)
	if ferr != nil {
		return nil, nil, errBad("INTERNAL", "账号读取失败")
	}
	if strings.TrimSpace(device) == "" {
		device = updated.DeviceID
	}
	pair, perr := s.IssueTokens(accountID, device)
	if perr != nil {
		return nil, nil, perr
	}
	return updated, pair, nil
}

func (s *Service) emailTaken(email, exceptAccountID string) bool {
	q := `SELECT COUNT(1) FROM accounts WHERE lower(email)=lower(?) AND deleted_at IS NULL`
	args := []any{email}
	if exceptAccountID != "" {
		q += ` AND id<>?`
		args = append(args, exceptAccountID)
	}
	var n int
	_ = s.DB.QueryRow(q, args...).Scan(&n)
	return n > 0
}

func (s *Service) usernameTaken(username, exceptAccountID string) bool {
	q := `SELECT COUNT(1) FROM accounts WHERE lower(username)=? AND deleted_at IS NULL`
	args := []any{username}
	if exceptAccountID != "" {
		q += ` AND id<>?`
		args = append(args, exceptAccountID)
	}
	var n int
	_ = s.DB.QueryRow(q, args...).Scan(&n)
	return n > 0
}

// mapAccountUniqueErr 唯一索引冲突 → 稳定错误码。
func mapAccountUniqueErr(err error) error {
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "idx_accounts_username") || strings.Contains(msg, "username"):
		return errBad("USERNAME_TAKEN", "这个用户名已被占用，换一个试试")
	case strings.Contains(msg, "email"):
		return errBad("EMAIL_TAKEN", "这个邮箱已被注册")
	default:
		return errBad("INTERNAL", err.Error())
	}
}

func randomCode6() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func emailCodeHash(email, purpose, code string) string {
	sum := sha256.Sum256([]byte("emailcode|" + email + "|" + purpose + "|" + strings.TrimSpace(code)))
	return hex.EncodeToString(sum[:])
}
