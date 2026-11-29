// Package account 账号域：注册账号体系（v3 新产品 · 面向发布）。
// 哲学（继承 alpha14 并升级）：极薄账户层只做认证与会话；配额在 ledger（M1-D）、
// 业务状态在各域表；本包不碰业务。所有资产以 account_id 串联（单一用户铁律）。
// 密码：argon2id（RFC 9106 推荐参数）；token：随机 32B，DB 只存 SHA-256 哈希。
package account

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

/* ---------- 参数 ---------- */

const (
	accessTTL  = 30 * time.Minute    // access token 有效期
	refreshTTL = 30 * 24 * time.Hour // refresh token 有效期（30 天）
)

var (
	// argon2id 参数（RFC 9106 第二推荐档：64MB 内存、t=3、p=4）
	argonTime    = uint32(3)
	argonMemory  = uint32(64 * 1024)
	argonThreads = uint8(4)
	argonKeyLen  = uint32(32)
	argonSaltLen = 16
)

// ErrNotFound 通用未找到
var ErrNotFound = errors.New("account: not found")

// 邮箱正则：本地部允许 RFC 5322 atext 字符（含反引号）；域名至少一段 TLD
var emailRe = regexp.MustCompile("^[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)+$")

/* ---------- 模型 ---------- */

// Account 账号（accounts 表）
type Account struct {
	ID          string
	Email       string
	PassHash    string // argon2id 编码串（空=SIWA/设备号-only 账号）
	SIWASub     string // Sign in with Apple 的 sub（唯一）
	DeviceID    string // 设备号直连标识（v3.9.6 注册后置；唯一，空=非设备号账户）
	DisplayName string
	Banned      bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
	// r70 注册闭环：用户名（唯一、lower、3-24、字母数字下划线）与邮箱验证时间。
	Username        string
	EmailVerifiedAt string // RFC3339；空=未验证
}

// EmailVerified 邮箱是否已验证。
func (a *Account) EmailVerified() bool {
	return a != nil && strings.TrimSpace(a.EmailVerifiedAt) != ""
}

// NeedsEmailVerification 是否需要先验证邮箱：只对「有密码的正式账号」生效；
// 设备号/SIWA 账号（pass_hash 为空）不受业务闸影响（注册后置的产品形态）。
func (a *Account) NeedsEmailVerification() bool {
	return a != nil && a.PassHash != "" && strings.TrimSpace(a.EmailVerifiedAt) == ""
}

// Session 会话（access/refresh 双 token；kind 区分）
type Session struct {
	ID        string
	AccountID string
	Kind      string // access | refresh
	TokenHash string
	Device    string
	ExpiresAt time.Time
	CreatedAt time.Time
}

/* ---------- 密码 ---------- */

// HashPassword argon2id 编码（PHC 字符串格式，自带盐与参数，可平滑升级参数）
func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	// $argon2id$v=19$m=65536,t=3,p=4$<salt_b64>$<hash_b64>
	return "$argon2id$v=19$m=" + itoa(argonMemory) + ",t=" + itoa(argonTime) + ",p=" + itoa(uint32(argonThreads)) +
		"$" + b64(salt) + "$" + b64(key), nil
}

// VerifyPassword 校验（解析 PHC 串参数重算比对，常数时间）
func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var m, t, p uint32
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	salt, err := unb64(parts[4])
	if err != nil {
		return false
	}
	want, err := unb64(parts[5])
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, t, m, uint8(p), uint32(len(want)))
	return constantTimeEq(got, want)
}

/* ---------- 校验 ---------- */

// deviceIDRe 设备号格式：8-64 位字母/数字/下划线/中划线（客户端 UUID 去连字符即满足）
var deviceIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// ValidateEmail 邮箱格式
func ValidateEmail(email string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	return len(email) <= 254 && emailRe.MatchString(email)
}

// ValidatePassword 密码策略（r70 用户拍板，前后端一致）：
// ≥8 字符，且同时包含大写字母、小写字母、数字；不允许纯空白。
func ValidatePassword(pw string) bool {
	if utf8.RuneCountInString(pw) < 8 || utf8.RuneCountInString(pw) > 128 {
		return false
	}
	var upper, lower, digit bool
	for _, r := range pw {
		switch {
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsLower(r):
			lower = true
		case unicode.IsDigit(r):
			digit = true
		}
	}
	if strings.TrimSpace(pw) == "" {
		return false
	}
	return upper && lower && digit
}

/* ---------- Service ---------- */

// Service 账号服务（依赖注入 sql.DB）
type Service struct {
	DB *sql.DB
}

// New 构造
func New(db *sql.DB) *Service { return &Service{DB: db} }

// Register 注册：email+密码 → 账号（邮箱唯一；事务原子）
func (s *Service) Register(email, password, device string) (*Account, *TokenPair, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if !ValidateEmail(email) {
		return nil, nil, errBad("EMAIL_INVALID", "邮箱格式不正确")
	}
	if !ValidatePassword(password) {
		return nil, nil, errBad("PASSWORD_WEAK", "密码至少 8 位")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return nil, nil, errBad("INTERNAL", "密码处理失败")
	}
	id, err := newID("acct")
	if err != nil {
		return nil, nil, errBad("INTERNAL", "ID 生成失败")
	}
	now := time.Now().UTC()
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, nil, errBad("INTERNAL", err.Error())
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO accounts(id,email,pass_hash,display_name,email_verified_at,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
		id, email, hash, emailName(email), now.Format(time.RFC3339), now.Format(time.RFC3339), now.Format(time.RFC3339))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, nil, errBad("EMAIL_TAKEN", "这个邮箱已经注册过了")
		}
		return nil, nil, errBad("INTERNAL", err.Error())
	}
	pair, err := issuePair(tx, id, device, now)
	if err != nil {
		return nil, nil, errBad("INTERNAL", err.Error())
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, errBad("INTERNAL", err.Error())
	}
	acc := &Account{ID: id, Email: email, PassHash: hash, DisplayName: emailName(email), CreatedAt: now, UpdatedAt: now}
	return acc, pair, nil
}

// Login 登录：校验密码 → 签发 token 对
func (s *Service) Login(email, password, device string) (*Account, *TokenPair, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	acc, err := s.findByEmail(email)
	if err != nil {
		// 统一错误信息防枚举
		return nil, nil, errBad("UNAUTHORIZED", "邮箱或密码不正确")
	}
	if acc.Banned {
		return nil, nil, errBad("ACCOUNT_BANNED", "账号已被封禁，联系 support@notetooffer.com")
	}
	if acc.PassHash == "" || !VerifyPassword(password, acc.PassHash) {
		return nil, nil, errBad("UNAUTHORIZED", "邮箱或密码不正确")
	}
	// r70：未验证邮箱的正式账号可登录浏览，但业务接口会被拒；登录口明确提示可重发验证码。
	if acc.NeedsEmailVerification() {
		return nil, nil, errBad("EMAIL_NOT_VERIFIED", "邮箱未验证：请先完成邮箱验证码校验（可重新发送验证码）")
	}
	pair, err := s.issuePairTx(acc.ID, device)
	if err != nil {
		return nil, nil, errBad("INTERNAL", err.Error())
	}
	return acc, pair, nil
}

// LoginDevice 设备号直连（v3.9.6 注册后置）：device_id 找号 → 没有就建（占位邮箱，展示名“本机用户”）。
// 首启免注册即用，全部资产记在同一 account_id 名下；后续 BindEmail 原地升级为正式账号（数据无缝）。
func (s *Service) LoginDevice(deviceID, device string) (*Account, *TokenPair, error) {
	acc, pair, _, err := s.LoginDeviceWithStatus(deviceID, device)
	return acc, pair, err
}

// LoginDeviceWithStatus 同 LoginDevice，并返回本次是否首次创建账号（用于注册赠权益）。
func (s *Service) LoginDeviceWithStatus(deviceID, device string) (*Account, *TokenPair, bool, error) {
	deviceID = strings.TrimSpace(deviceID)
	if !deviceIDRe.MatchString(deviceID) {
		return nil, nil, false, errBad("DEVICE_INVALID", "设备标识不合法")
	}
	acc, err := s.findByDevice(deviceID)
	created := false
	if errors.Is(err, ErrNotFound) {
		id, err := newID("acct")
		if err != nil {
			return nil, nil, false, errBad("INTERNAL", "ID 生成失败")
		}
		now := time.Now().UTC()
		// 占位邮箱仅保证 accounts.email 唯一约束；device_id 才是真正的登录键
		email := "dev-" + strings.ToLower(deviceID) + "@device.pivotpath.app"
		_, ierr := s.DB.Exec(`INSERT INTO accounts(id,email,pass_hash,device_id,display_name,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
			id, email, "", deviceID, "本机用户", now.Format(time.RFC3339), now.Format(time.RFC3339))
		if ierr != nil {
			if strings.Contains(ierr.Error(), "UNIQUE") {
				acc, err = s.findByDevice(deviceID) // 并发撞号：读回既有账号
				if err != nil {
					return nil, nil, false, errBad("INTERNAL", err.Error())
				}
			} else {
				return nil, nil, false, errBad("INTERNAL", ierr.Error())
			}
		} else {
			created = true
			acc, err = s.findByDevice(deviceID)
			if err != nil {
				return nil, nil, false, errBad("INTERNAL", err.Error())
			}
		}
	} else if err != nil {
		return nil, nil, false, errBad("INTERNAL", err.Error())
	}
	if acc.Banned {
		return nil, nil, false, errBad("ACCOUNT_BANNED", "账号已被封禁，联系 support@notetooffer.com")
	}
	pair, err := s.issuePairTx(acc.ID, device)
	if err != nil {
		return nil, nil, false, errBad("INTERNAL", err.Error())
	}
	return acc, pair, created, nil
}

// BindEmail 设备号账户原地升级：绑邮箱+设密码（同 account_id，资产全保留）。
// 已有密码 → ALREADY_BOUND；邮箱被他号占用 → EMAIL_TAKEN（引导走登录切换回原账号）。
func (s *Service) BindEmail(accountID, email, password string) (*Account, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if !ValidateEmail(email) {
		return nil, errBad("EMAIL_INVALID", "邮箱格式不正确")
	}
	if !ValidatePassword(password) {
		return nil, errBad("PASSWORD_WEAK", "密码至少 8 位")
	}
	acc, err := s.findByID(accountID)
	if err != nil {
		return nil, errBad("UNAUTHORIZED", "请先登录")
	}
	if acc.PassHash != "" {
		return nil, errBad("ALREADY_BOUND", "当前账号已绑定邮箱，无需重复绑定")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return nil, errBad("INTERNAL", "密码处理失败")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.DB.Exec(`UPDATE accounts SET email=?, pass_hash=?, email_verified_at=?, display_name=CASE WHEN display_name='本机用户' THEN ? ELSE display_name END, updated_at=? WHERE id=?`,
		email, hash, now, emailName(email), now, accountID); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, errBad("EMAIL_TAKEN", "这个邮箱已被别的账号使用：退出后在登录页用它登录即可回到原账号")
		}
		return nil, errBad("INTERNAL", err.Error())
	}
	return s.findByID(accountID)
}

// LoginApple SIWA：按 sub 找或建账号（凭据验签在 httpapi 层完成——本函数只管账号域；
// 只有真实验签通过的请求才会走到这里）
func (s *Service) LoginApple(sub, email, device string) (*Account, *TokenPair, error) {
	if sub == "" {
		return nil, nil, errBad("SIWA_INVALID", "Apple 凭据缺少 sub")
	}
	acc, err := s.findBySIWA(sub)
	if errors.Is(err, ErrNotFound) {
		// 自动建号：SIWA-only（无密码）
		id, _ := newID("acct")
		now := time.Now().UTC()
		display := email
		if display == "" {
			display = "Apple 用户 " + sub[:8]
		}
		_, err = s.DB.Exec(`INSERT INTO accounts(id,email,pass_hash,siwa_sub,display_name,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
			id, coalesceEmail(email, sub), "", sub, display, now.Format(time.RFC3339), now.Format(time.RFC3339))
		if err != nil {
			// 邮箱撞库（该 email 已被密码账号占用）→ 走绑定流程：把 siwa_sub 挂到既有账号（Apple 私邮中转唯一性由 sub 保证）
			if strings.Contains(err.Error(), "UNIQUE") && email != "" {
				_, uerr := s.DB.Exec(`UPDATE accounts SET siwa_sub=?, updated_at=? WHERE email=?`,
					sub, now.Format(time.RFC3339), strings.ToLower(email))
				if uerr != nil {
					return nil, nil, errBad("INTERNAL", uerr.Error())
				}
				acc, err = s.findBySIWA(sub)
				if err != nil {
					return nil, nil, errBad("INTERNAL", err.Error())
				}
			} else {
				return nil, nil, errBad("INTERNAL", err.Error())
			}
		} else {
			acc, err = s.findBySIWA(sub)
			if err != nil {
				return nil, nil, errBad("INTERNAL", err.Error())
			}
		}
	} else if err != nil {
		return nil, nil, errBad("INTERNAL", err.Error())
	}
	if acc.Banned {
		return nil, nil, errBad("ACCOUNT_BANNED", "账号已被封禁")
	}
	pair, err := s.issuePairTx(acc.ID, device)
	if err != nil {
		return nil, nil, errBad("INTERNAL", err.Error())
	}
	return acc, pair, nil
}

// Refresh 换发：refresh token → 新 token 对（旋转：旧 refresh 作废）
func (s *Service) Refresh(refreshToken, device string) (*TokenPair, error) {
	hash := hashToken(refreshToken)
	row := s.DB.QueryRow(`SELECT id, account_id, device, expires_at, revoked_at FROM sessions WHERE token_hash=? AND kind='refresh'`, hash)
	var id, accountID, dev, exp string
	var revoked sql.NullString
	if err := row.Scan(&id, &accountID, &dev, &exp, &revoked); err != nil {
		return nil, errBad("UNAUTHORIZED", "登录已失效，请重新登录")
	}
	if revoked.Valid {
		return nil, errBad("UNAUTHORIZED", "登录已失效，请重新登录")
	}
	if expired(exp) {
		return nil, errBad("TOKEN_EXPIRED", "登录已过期，请重新登录")
	}
	// 旋转 + 下发新对（单事务）
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, errBad("INTERNAL", err.Error())
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	if _, err := tx.Exec(`UPDATE sessions SET revoked_at=? WHERE id=?`, now.Format(time.RFC3339), id); err != nil {
		return nil, errBad("INTERNAL", err.Error())
	}
	pair, err := issuePair(tx, accountID, dev, now)
	if err != nil {
		return nil, errBad("INTERNAL", err.Error())
	}
	if err := tx.Commit(); err != nil {
		return nil, errBad("INTERNAL", err.Error())
	}
	return pair, nil
}

// Logout 登出：作废该 access 对应会话链（按 account+device 全撤；简单粗暴安全）
func (s *Service) Logout(accessToken string) error {
	hash := hashToken(accessToken)
	var accountID string
	err := s.DB.QueryRow(`SELECT account_id FROM sessions WHERE token_hash=? AND kind='access'`, hash).Scan(&accountID)
	if err != nil {
		return nil // 幂等：无效 token 登出 = 成功
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.DB.Exec(`UPDATE sessions SET revoked_at=? WHERE account_id=? AND revoked_at IS NULL`, now, accountID)
	return err
}

// Authenticate Bearer access token → 账号（路由中间件用）
func (s *Service) Authenticate(accessToken string) (*Account, error) {
	hash := hashToken(accessToken)
	row := s.DB.QueryRow(`
                SELECT a.id, a.email, a.pass_hash, COALESCE(a.siwa_sub,''), COALESCE(a.device_id,''),
                       a.display_name, a.banned, a.created_at, a.updated_at,
                       COALESCE(a.username,''), COALESCE(a.email_verified_at,''), s.expires_at, s.revoked_at
                FROM sessions s JOIN accounts a ON a.id = s.account_id
                WHERE s.token_hash=? AND s.kind='access'`, hash)
	var acc Account
	var passHash, siwa, created, updated, username, emailVerified, exp string
	var revoked sql.NullString
	err := row.Scan(&acc.ID, &acc.Email, &passHash, &siwa, &acc.DeviceID, &acc.DisplayName, &acc.Banned,
		&created, &updated, &username, &emailVerified, &exp, &revoked)
	if err != nil {
		return nil, errBad("UNAUTHORIZED", "请先登录")
	}
	if revoked.Valid || expired(exp) {
		return nil, errBad("UNAUTHORIZED", "登录已过期，请重新登录")
	}
	if acc.Banned {
		return nil, errBad("ACCOUNT_BANNED", "账号已被封禁")
	}
	acc.PassHash, acc.SIWASub = passHash, siwa
	acc.Username, acc.EmailVerifiedAt = username, emailVerified
	acc.CreatedAt, acc.UpdatedAt = parseTime(created), parseTime(updated)
	return &acc, nil
}

/* ---------- 内部 ---------- */

type apiErr struct {
	Code string
	Msg  string
}

func (e *apiErr) Error() string { return e.Code + ": " + e.Msg }

func errBad(code, msg string) error { return &apiErr{Code: code, Msg: msg} }

// AsAPIErr 提取业务错误码（httpapi 适配用）
func AsAPIErr(err error) (code, msg string, ok bool) {
	if ae, is := err.(*apiErr); is {
		return ae.Code, ae.Msg, true
	}
	return "", "", false
}

// TokenPair 双 token
type TokenPair struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"expires_at"` // access 过期时间
}

const accountSelectCols = `id,email,pass_hash,COALESCE(siwa_sub,''),COALESCE(device_id,''),display_name,banned,created_at,updated_at,COALESCE(username,''),COALESCE(email_verified_at,'')`

func (s *Service) findByEmail(email string) (*Account, error) {
	// r70：邮箱唯一性大小写不敏感（历史行可能混合大小写）。
	row := s.DB.QueryRow(`SELECT `+accountSelectCols+` FROM accounts WHERE lower(email)=lower(?) AND deleted_at IS NULL`, email)
	return scanAccount(row)
}

func (s *Service) findBySIWA(sub string) (*Account, error) {
	row := s.DB.QueryRow(`SELECT `+accountSelectCols+` FROM accounts WHERE siwa_sub=? AND deleted_at IS NULL`, sub)
	return scanAccount(row)
}

func (s *Service) findByDevice(deviceID string) (*Account, error) {
	row := s.DB.QueryRow(`SELECT `+accountSelectCols+` FROM accounts WHERE device_id=? AND deleted_at IS NULL`, deviceID)
	return scanAccount(row)
}

func (s *Service) findByID(id string) (*Account, error) {
	row := s.DB.QueryRow(`SELECT `+accountSelectCols+` FROM accounts WHERE id=? AND deleted_at IS NULL`, id)
	return scanAccount(row)
}

func scanAccount(row *sql.Row) (*Account, error) {
	var a Account
	var created, updated string
	err := row.Scan(&a.ID, &a.Email, &a.PassHash, &a.SIWASub, &a.DeviceID, &a.DisplayName, &a.Banned, &created, &updated, &a.Username, &a.EmailVerifiedAt)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	a.CreatedAt = parseTime(created)
	a.UpdatedAt = parseTime(updated)
	return &a, nil
}

// parseTime RFC3339 宽松解析（SQLite 驱动对 TEXT→time.Time 的 Scan 不支持，统一 string 接收再解析）
func parseTime(s string) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	return time.Time{}
}

func (s *Service) issuePairTx(accountID, device string) (*TokenPair, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	pair, err := issuePair(tx, accountID, device, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return pair, nil
}

func issuePair(tx *sql.Tx, accountID, device string, now time.Time) (*TokenPair, error) {
	access, err := randToken()
	if err != nil {
		return nil, err
	}
	refresh, err := randToken()
	if err != nil {
		return nil, err
	}
	expA := now.Add(accessTTL)
	expR := now.Add(refreshTTL)
	for _, s := range []struct {
		kind  string
		token string
		exp   time.Time
	}{
		{"access", access, expA},
		{"refresh", refresh, expR},
	} {
		id, err := newID("sess")
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`INSERT INTO sessions(id,account_id,kind,token_hash,device,expires_at,created_at) VALUES(?,?,?,?,?,?,?)`,
			id, accountID, s.kind, hashToken(s.token), device, s.exp.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
			return nil, err
		}
	}
	return &TokenPair{AccessToken: access, RefreshToken: refresh, ExpiresAt: expA}, nil
}

func randToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

func newID(prefix string) (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(b), nil
}

func expired(rfc3339 string) bool {
	t, err := time.Parse(time.RFC3339, rfc3339)
	return err != nil || t.Before(time.Now().UTC())
}

func emailName(email string) string {
	if i := strings.Index(email, "@"); i > 0 {
		return email[:i]
	}
	return email
}

func coalesceEmail(email, sub string) string {
	if strings.TrimSpace(email) != "" {
		return strings.ToLower(strings.TrimSpace(email))
	}
	// Apple 私邮中转或未授权邮箱：用 sub 造占位唯一邮箱（不冲突）
	return sub + "@privaterelay.pivotpath.app"
}

/* ---------- 小工具（避免引入额外依赖） ---------- */

func b64(b []byte) string { return hex.EncodeToString(b) }

func unb64(s string) ([]byte, error) { return hex.DecodeString(s) }

func itoa(v uint32) string { return fmt.Sprintf("%d", v) }

func constantTimeEq(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := range a {
		v |= a[i] ^ b[i]
	}
	return v == 0
}
