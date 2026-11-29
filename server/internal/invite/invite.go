// Package invite — 邀请制灰度邀请码（r17）。
//
// 口径（用户 2026-11-16 拍板）：
//   - 灰度不收费，邀请码免费准入；一码一账号（used_by 唯一账号）；
//   - 邀请码只写 entitlements（sku=<gray.id>_<days>d、source=invite、expires_at=now+days），
//     **不写 purchases、不扣钱、不写事件/漏斗表**；
//   - 天数/次数来自 config_items 的 catalog.gray_sku（可配置 SKU），不写死 30 天/3 次；
//   - 过期/已用/撤销给明确业务错误码；重复兑换（同一账号同一码）幂等返回已激活；
//   - 管理端批量生成/列表/撤销都写 admin_audit（只记 code/天数/备注，不记用户隐私）。
package invite

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/entitlements"
)

// 业务错误码（与 httpapi 信封同义；客户端按码分支）。
const (
	CodeRequired    = "INVITE_CODE_REQUIRED"
	CodeNotFound    = "INVITE_NOT_FOUND"
	CodeExpired     = "INVITE_EXPIRED"
	CodeUsed        = "INVITE_USED"
	CodeRevoked     = "INVITE_REVOKED"
	CodeClosed      = "INVITE_CLOSED"
	CodeInvalidDays = "INVITE_BAD_DAYS"
	CodeBadSKU      = "INVITE_BAD_SKU"
	CodeBadBatch    = "INVITE_BAD_BATCH"
	CodeInternal    = "INVITE_INTERNAL"
)

// Error 邀请码业务错误（HTTPStatus 由 httpapi 直接使用）。
type Error struct {
	Code string `json:"code"`
	Msg  string `json:"message"`
	HTTP int    `json:"-"`
}

func (e *Error) Error() string { return e.Msg }

// AsError 提取 *Error。
func AsError(err error) (*Error, bool) {
	if e, ok := err.(*Error); ok {
		return e, true
	}
	return nil, false
}

func errf(code string, http int, format string, args ...any) error {
	return &Error{Code: code, HTTP: http, Msg: fmt.Sprintf(format, args...)}
}

// Service 邀请码服务（无状态，每次读库）。
type Service struct {
	DB *sql.DB
}

// New 构造。
func New(db *sql.DB) *Service { return &Service{DB: db} }

// Code 邀请码一行（管理端列表/生成回执）。
type Code struct {
	Code      string `json:"code"`
	MaxUses   int    `json:"max_uses"`
	UsedCount int    `json:"used_count"`
	UsedBy    string `json:"used_by,omitempty"`
	UsedAt    string `json:"used_at,omitempty"`
	GrantDays int    `json:"grant_days"`
	ExpiresAt string `json:"expires_at,omitempty"`
	Note      string `json:"note,omitempty"`
	SKU       string `json:"sku_id,omitempty"`
	BatchID   string `json:"batch_id,omitempty"`
	BatchName string `json:"batch_name,omitempty"`
	Channel   string `json:"channel,omitempty"`
	Campaign  string `json:"campaign,omitempty"`
	CreatedBy string `json:"created_by"`
	CreatedAt string `json:"created_at"`
	RevokedAt string `json:"revoked_at,omitempty"`
	Status    string `json:"status"` // unused | used | revoked | expired
}

// Result 兑换结果（成功）。
type Result struct {
	Code          string `json:"code"`
	SKU           string `json:"sku"`
	BatchID       string `json:"batch_id,omitempty"`
	BatchName     string `json:"batch_name,omitempty"`
	Channel       string `json:"channel,omitempty"`
	Campaign      string `json:"campaign,omitempty"`
	Tier          string `json:"tier"`
	Days          int    `json:"grant_days"`
	ExpiresAt     string `json:"expires_at"`
	AlreadyActive bool   `json:"already_active"` // 同账号重复兑换：幂等返回已激活
}

// DaysRemaining 剩余天数（向上取整；已过期/空 → 0）。
func DaysRemaining(expiresAt string, now time.Time) int {
	if strings.TrimSpace(expiresAt) == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, expiresAt)
	if err != nil {
		return 0
	}
	d := t.Sub(now)
	if d <= 0 {
		return 0
	}
	days := int(d / (24 * time.Hour))
	if d%(24*time.Hour) != 0 {
		days++
	}
	return days
}

// CanonicalKey 归一化用户输入（大写、去空格/连字符）用于查找；表中 code 保留展示格式。
func CanonicalKey(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(raw)) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// codeAlphabet 去掉易混字符（I/O/0/1）。
const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func randomCode() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("PP-")
	for i, v := range buf {
		if i == 4 {
			b.WriteByte('-')
		}
		b.WriteByte(codeAlphabet[int(v)%len(codeAlphabet)])
	}
	return b.String(), nil
}

func randomID(prefix string) string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return prefix + hex.EncodeToString([]byte(time.Now().UTC().Format("150405.000")))
	}
	return prefix + hex.EncodeToString(buf)
}

/* ---------- 生成 / 列表 / 撤销 ---------- */

// Generate 批量生成邀请码（单事务；code 冲突重试）。
//   - skuID 空 → 旧 gray 行为（days<=0 读 catalog.gray_sku.period_days）；
//   - skuID 非空 → 必须存在且 active、kind 允许 invite/subscription；days<=0 用该 SKU period_days。
//
// expiresInDays<=0 → 邀请码本身不过期。
func (s *Service) Generate(actor string, count, days, expiresInDays int, note, skuID, channel, campaign string) ([]Code, error) {
	return s.insertCodes(actor, count, days, expiresInDays, note, skuID, channel, campaign, "")
}

// Batch 邀请批次（r49）：批次绑定 SKU/渠道/天数，并快照该 SKU 的 grants；改权益=新建批次。
type Batch struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	SKU       string         `json:"sku_id"`
	Channel   string         `json:"channel,omitempty"`
	Campaign  string         `json:"campaign,omitempty"`
	Days      int            `json:"days"`
	Grants    map[string]int `json:"grants"`
	Note      string         `json:"note,omitempty"`
	Active    bool           `json:"active"`
	CreatedBy string         `json:"created_by"`
	CreatedAt string         `json:"created_at"`
	UpdatedAt string         `json:"updated_at"`
	CodeCount int            `json:"code_count,omitempty"`
	UsedCount int            `json:"used_count,omitempty"`
}

// CreateBatch 创建批次：SKU 必须存在且 active、kind∈invite/subscription；grants 快照进批次。
func (s *Service) CreateBatch(actor, name, skuID string, days int, note string) (*Batch, error) {
	skuID = strings.ToLower(strings.TrimSpace(skuID))
	if skuID == "" {
		return nil, errf(CodeBadSKU, 400, "batch 必须选择 SKU")
	}
	item, ok := configcatalog.LoadCatalogSKU(s.DB, skuID)
	if !ok {
		return nil, errf(CodeBadSKU, 400, "SKU 不存在：%s", skuID)
	}
	if !item.Active {
		return nil, errf(CodeBadSKU, 400, "SKU 已停用：%s", skuID)
	}
	if item.Kind != "invite" && item.Kind != "subscription" {
		return nil, errf(CodeBadSKU, 400, "该 SKU 不能用于邀请批次（只允许 invite/subscription）：%s", skuID)
	}
	if days <= 0 {
		days = item.PeriodDays
	}
	if days < 1 || days > 3650 {
		return nil, errf(CodeInvalidDays, 400, "发放天数必须在 1–3650 天之间（收到 %d）", days)
	}
	actor = strings.TrimSpace(actor)
	if actor == "" {
		actor = "admin"
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = item.Name
	}
	grants, _ := json.Marshal(item.Grants)
	now := time.Now().UTC().Format(time.RFC3339)
	id := "ib_" + randomCodeSuffix()
	_, err := s.DB.Exec(`INSERT INTO invite_batches
		(id,name,sku_id,days,grants_json,note,active,created_by,created_at,updated_at)
		VALUES(?,?,?,?,?,?,1,?,?,?)`,
		id, name, skuID, days, string(grants), strings.TrimSpace(note), actor, now, now)
	if err != nil {
		return nil, errf(CodeInternal, 500, "创建批次失败：%v", err)
	}
	audit, _ := json.Marshal(map[string]any{"batch_id": id, "name": name, "sku_id": skuID, "days": days})
	_, _ = s.DB.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, actor, "invite_batch_create", id, "", string(audit), now)
	return s.batchByID(id)
}

// ListBatches 批次列表（含生成/已用计数）。
func (s *Service) ListBatches(limit int) ([]Batch, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	rows, err := s.DB.Query(`SELECT b.id,b.name,b.sku_id,b.days,b.grants_json,
		b.note,b.active,b.created_by,b.created_at,b.updated_at,
		(SELECT COUNT(*) FROM invite_codes c WHERE c.batch_id=b.id),
		(SELECT COUNT(*) FROM invite_codes c WHERE c.batch_id=b.id AND c.used_by<>'')
		FROM invite_batches b ORDER BY b.created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, errf(CodeInternal, 500, "读取批次失败：%v", err)
	}
	defer rows.Close()
	out := []Batch{}
	for rows.Next() {
		var b Batch
		var grants string
		var active int
		if rows.Scan(&b.ID, &b.Name, &b.SKU, &b.Days, &grants,
			&b.Note, &active, &b.CreatedBy, &b.CreatedAt, &b.UpdatedAt, &b.CodeCount, &b.UsedCount) != nil {
			continue
		}
		b.Active = active == 1
		_ = json.Unmarshal([]byte(grants), &b.Grants)
		out = append(out, b)
	}
	return out, nil
}

// SetBatchActive 停用/启用批次（停用只阻止生成新码；已发码仍可兑）。
func (s *Service) SetBatchActive(id string, active bool, actor string) (*Batch, error) {
	id = strings.TrimSpace(id)
	if _, err := s.batchByID(id); err != nil {
		return nil, err
	}
	v := 0
	if active {
		v = 1
	}
	actor = strings.TrimSpace(actor)
	if actor == "" {
		actor = "admin"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.DB.Exec(`UPDATE invite_batches SET active=?, updated_at=? WHERE id=?`, v, now, id); err != nil {
		return nil, errf(CodeInternal, 500, "更新批次失败：%v", err)
	}
	audit, _ := json.Marshal(map[string]any{"batch_id": id, "active": active})
	_, _ = s.DB.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, actor, "invite_batch_toggle", id, "", string(audit), now)
	return s.batchByID(id)
}

func (s *Service) batchByID(id string) (*Batch, error) {
	var b Batch
	var grants string
	var active int
	err := s.DB.QueryRow(`SELECT id,name,sku_id,days,grants_json,note,active,created_by,created_at,updated_at
		FROM invite_batches WHERE id=?`, id).
		Scan(&b.ID, &b.Name, &b.SKU, &b.Days, &grants, &b.Note, &active,
			&b.CreatedBy, &b.CreatedAt, &b.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, errf(CodeBadBatch, 404, "邀请批次不存在")
	}
	if err != nil {
		return nil, errf(CodeInternal, 500, "读取批次失败：%v", err)
	}
	b.Active = active == 1
	_ = json.Unmarshal([]byte(grants), &b.Grants)
	return &b, nil
}

// GenerateInBatch 按批次生成码：batch_id/sku/channel/campaign/days 全部取批次；停用批次拒绝。
func (s *Service) GenerateInBatch(actor, batchID string, count, expiresInDays int, note string) ([]Code, error) {
	b, err := s.batchByID(strings.TrimSpace(batchID))
	if err != nil {
		return nil, err
	}
	if !b.Active {
		return nil, errf(CodeBadBatch, 409, "批次已停用，不能生成新码（已发码仍可兑换）")
	}
	if strings.TrimSpace(note) == "" {
		note = b.Note
	}
	return s.insertCodes(actor, count, b.Days, expiresInDays, note, b.SKU, "", "", b.ID)
}

// insertCodes 生成邀请码（单事务；旧 Generate 与批次 GenerateInBatch 共用）。
func (s *Service) insertCodes(actor string, count, days, expiresInDays int, note, skuID, channel, campaign, batchID string) ([]Code, error) {
	if count <= 0 {
		count = 1
	}
	if count > 200 {
		count = 200
	}
	g := configcatalog.LoadGraySKU(s.DB)
	skuID = strings.ToLower(strings.TrimSpace(skuID))
	channel = strings.TrimSpace(channel)
	campaign = strings.TrimSpace(campaign)
	batchID = strings.TrimSpace(batchID)
	if skuID != "" {
		item, ok := configcatalog.LoadCatalogSKU(s.DB, skuID)
		if !ok {
			return nil, errf(CodeBadSKU, 400, "SKU 不存在：%s", skuID)
		}
		if !item.Active {
			return nil, errf(CodeBadSKU, 400, "SKU 已停用：%s", skuID)
		}
		if item.Kind != "invite" && item.Kind != "subscription" {
			return nil, errf(CodeBadSKU, 400, "该 SKU 不能用于邀请码（只允许 invite/subscription）：%s（kind=%s）", skuID, item.Kind)
		}
		if days <= 0 {
			days = item.PeriodDays
		}
	} else if days <= 0 {
		days = g.PeriodDays
	}
	if days < 1 || days > 3650 {
		return nil, errf(CodeInvalidDays, 400, "发放天数必须在 1–3650 天之间（收到 %d）", days)
	}
	if actor = strings.TrimSpace(actor); actor == "" {
		actor = "admin"
	}
	note = strings.TrimSpace(note)
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	expiresAt := ""
	if expiresInDays > 0 {
		if expiresInDays > 3650 {
			expiresInDays = 3650
		}
		expiresAt = now.Add(time.Duration(expiresInDays) * 24 * time.Hour).Format(time.RFC3339)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, errf(CodeInternal, 500, "生成邀请码失败：%v", err)
	}
	defer tx.Rollback()
	out := make([]Code, 0, count)
	for i := 0; i < count; i++ {
		var code string
		inserted := false
		for attempt := 0; attempt < 20; attempt++ {
			c, cerr := randomCode()
			if cerr != nil {
				return nil, errf(CodeInternal, 500, "生成邀请码失败：%v", cerr)
			}
			res, ierr := tx.Exec(`INSERT INTO invite_codes(code,max_uses,used_count,used_by,used_at,grant_days,expires_at,note,sku_id,batch_id,channel,campaign,created_by,created_at,revoked_at)
				VALUES(?,1,0,'','',?,?,?,?,?,?,?,?,?,'')`, c, days, expiresAt, note, skuID, batchID, channel, campaign, actor, nowStr)
			if ierr != nil {
				continue
			}
			if n, _ := res.RowsAffected(); n > 0 {
				code = c
				inserted = true
				break
			}
		}
		if !inserted {
			return nil, errf(CodeInternal, 500, "邀请码生成冲突，请重试")
		}
		out = append(out, Code{Code: code, MaxUses: 1, GrantDays: days, ExpiresAt: expiresAt,
			Note: note, SKU: skuID, BatchID: batchID, Channel: channel, Campaign: campaign,
			CreatedBy: actor, CreatedAt: nowStr, Status: "unused"})
	}
	audit, _ := json.Marshal(map[string]any{"count": len(out), "grant_days": days,
		"expires_in_days": expiresInDays, "note": note, "sku_id": skuID, "batch_id": batchID,
		"channel": channel, "campaign": campaign, "codes": codesOf(out)})
	if _, err := tx.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, actor, "invite_generate", "invite_codes", "", string(audit), nowStr); err != nil {
		return nil, errf(CodeInternal, 500, "邀请码审计写入失败：%v", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, errf(CodeInternal, 500, "生成邀请码失败：%v", err)
	}
	// 回填批次名（列表展示用）
	if batchID != "" {
		if b, berr := s.batchByID(batchID); berr == nil {
			for i := range out {
				out[i].BatchName = b.Name
			}
		}
	}
	return out, nil
}

func randomCodeSuffix() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func codesOf(list []Code) []string {
	out := make([]string, 0, len(list))
	for _, c := range list {
		out = append(out, c.Code)
	}
	return out
}

// List 列表（按创建时间倒序；status 过滤 unused|used|revoked|expired）。
func (s *Service) List(limit int, status string) ([]Code, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := s.DB.Query(`SELECT c.code,c.max_uses,c.used_count,c.used_by,c.used_at,c.grant_days,
		COALESCE(c.expires_at,''),COALESCE(c.note,''),COALESCE(c.sku_id,''),COALESCE(c.channel,''),COALESCE(c.campaign,''),
		COALESCE(c.batch_id,''),COALESCE(b.name,''),c.created_by,c.created_at,COALESCE(c.revoked_at,'')
		FROM invite_codes c LEFT JOIN invite_batches b ON b.id=c.batch_id
		ORDER BY c.created_at DESC, c.code DESC LIMIT ?`, limit)
	if err != nil {
		return nil, errf(CodeInternal, 500, "读取邀请码失败：%v", err)
	}
	defer rows.Close()
	now := time.Now().UTC().Format(time.RFC3339)
	want := strings.ToLower(strings.TrimSpace(status))
	out := []Code{}
	for rows.Next() {
		var c Code
		if err := rows.Scan(&c.Code, &c.MaxUses, &c.UsedCount, &c.UsedBy, &c.UsedAt, &c.GrantDays,
			&c.ExpiresAt, &c.Note, &c.SKU, &c.Channel, &c.Campaign, &c.BatchID, &c.BatchName,
			&c.CreatedBy, &c.CreatedAt, &c.RevokedAt); err != nil {
			return nil, errf(CodeInternal, 500, "读取邀请码失败：%v", err)
		}
		c.Status = codeStatus(c, now)
		if want != "" && want != "all" && c.Status != want {
			continue
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func codeStatus(c Code, now string) string {
	if strings.TrimSpace(c.RevokedAt) != "" {
		return "revoked"
	}
	if c.UsedBy != "" || (c.MaxUses > 0 && c.UsedCount >= c.MaxUses) {
		return "used"
	}
	if c.ExpiresAt != "" && c.ExpiresAt < now {
		return "expired"
	}
	return "unused"
}

// Get 按码读取（用户输入归一化后匹配；去连字符/空格/大小写不敏感）。
func (s *Service) Get(raw string) (Code, error) {
	k := CanonicalKey(raw)
	if k == "" {
		return Code{}, errf(CodeRequired, 400, "请输入邀请码")
	}
	var c Code
	err := s.DB.QueryRow(`SELECT c.code,c.max_uses,c.used_count,c.used_by,c.used_at,c.grant_days,
		COALESCE(c.expires_at,''),COALESCE(c.note,''),COALESCE(c.sku_id,''),COALESCE(c.channel,''),COALESCE(c.campaign,''),
		COALESCE(c.batch_id,''),COALESCE(b.name,''),c.created_by,c.created_at,COALESCE(c.revoked_at,'')
		FROM invite_codes c LEFT JOIN invite_batches b ON b.id=c.batch_id
		WHERE REPLACE(UPPER(c.code),'-','')=?`, k).
		Scan(&c.Code, &c.MaxUses, &c.UsedCount, &c.UsedBy, &c.UsedAt, &c.GrantDays,
			&c.ExpiresAt, &c.Note, &c.SKU, &c.Channel, &c.Campaign, &c.BatchID, &c.BatchName,
			&c.CreatedBy, &c.CreatedAt, &c.RevokedAt)
	if err == sql.ErrNoRows {
		return Code{}, errf(CodeNotFound, 404, "邀请码不存在，请检查后重试")
	}
	if err != nil {
		return Code{}, errf(CodeInternal, 500, "读取邀请码失败：%v", err)
	}
	c.Status = codeStatus(c, time.Now().UTC().Format(time.RFC3339))
	return c, nil
}

// Revoke 撤销邀请码（幂等：已撤销返回当前行）。
func (s *Service) Revoke(actor, raw, note string) (Code, error) {
	c, err := s.Get(raw)
	if err != nil {
		return Code{}, err
	}
	if strings.TrimSpace(actor) == "" {
		actor = "admin"
	}
	if strings.TrimSpace(c.RevokedAt) == "" {
		now := time.Now().UTC().Format(time.RFC3339)
		if _, err := s.DB.Exec(`UPDATE invite_codes SET revoked_at=?, note=CASE WHEN ?='' THEN note ELSE ? END WHERE code=?`,
			now, strings.TrimSpace(note), strings.TrimSpace(note), c.Code); err != nil {
			return Code{}, errf(CodeInternal, 500, "撤销邀请码失败：%v", err)
		}
		before, _ := json.Marshal(map[string]any{"code": c.Code, "revoked_at": c.RevokedAt})
		after, _ := json.Marshal(map[string]any{"code": c.Code, "revoked_at": now, "note": note})
		_, _ = s.DB.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
			VALUES(?,?,?,?,?,?)`, actor, "invite_revoke", c.Code, string(before), string(after), now)
	}
	return s.Get(c.Code)
}

/* ---------- 兑换 ---------- */

// Redeem 用户兑换：一码一账号；成功只写 entitlements（source=invite），不写 purchases/不扣钱。
func (s *Service) Redeem(accountID, raw string) (*Result, error) {
	if strings.TrimSpace(accountID) == "" {
		return nil, errf(CodeRequired, 400, "请先登录")
	}
	k := CanonicalKey(raw)
	if k == "" {
		return nil, errf(CodeRequired, 400, "请输入邀请码")
	}
	// 旧码（sku_id 空）继续受灰度开关控制；按 SKU 发放的码不受 gray active 影响（渠道/合作码）。
	// 灰度开关在读到码后按 c.SKU 分支判断。
	g := configcatalog.LoadGraySKU(s.DB)
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)

	tx, err := s.DB.Begin()
	if err != nil {
		return nil, errf(CodeInternal, 500, "兑换失败：%v", err)
	}
	defer tx.Rollback()

	var c Code
	err = tx.QueryRow(`SELECT code,max_uses,used_count,used_by,used_at,grant_days,
		COALESCE(expires_at,''),COALESCE(note,''),COALESCE(sku_id,''),COALESCE(channel,''),COALESCE(campaign,''),
		COALESCE(batch_id,''),created_by,created_at,COALESCE(revoked_at,'')
		FROM invite_codes WHERE REPLACE(UPPER(code),'-','')=?`, k).
		Scan(&c.Code, &c.MaxUses, &c.UsedCount, &c.UsedBy, &c.UsedAt, &c.GrantDays,
			&c.ExpiresAt, &c.Note, &c.SKU, &c.Channel, &c.Campaign, &c.BatchID, &c.CreatedBy, &c.CreatedAt, &c.RevokedAt)
	// r49：批次码以批次为准（sku/channel/campaign/days），并带批次名。
	if c.BatchID != "" {
		var bname, bsku string
		var bdays int
		if err := tx.QueryRow(`SELECT name,sku_id,days FROM invite_batches WHERE id=?`, c.BatchID).
			Scan(&bname, &bsku, &bdays); err == nil {
			c.BatchName = bname
			if bsku != "" {
				c.SKU = bsku
			}
			if c.GrantDays <= 0 {
				c.GrantDays = bdays
			}
		}
	}
	if err == sql.ErrNoRows {
		return nil, errf(CodeNotFound, 404, "邀请码不存在，请检查后重试")
	}
	if err != nil {
		return nil, errf(CodeInternal, 500, "读取邀请码失败：%v", err)
	}
	if c.SKU == "" && !g.InviteEnabled() {
		return nil, errf(CodeClosed, 409, "邀请制内测当前未开放新的邀请码兑换")
	}
	if c.SKU != "" {
		if _, ok := configcatalog.LoadCatalogSKU(s.DB, c.SKU); !ok {
			return nil, errf(CodeBadSKU, 409, "该邀请码绑定的 SKU 已不存在：%s", c.SKU)
		}
	}
	if strings.TrimSpace(c.RevokedAt) != "" {
		return nil, errf(CodeRevoked, 409, "邀请码已被撤销，请向管理员申请新的邀请码")
	}
	if c.ExpiresAt != "" && c.ExpiresAt < nowStr {
		return nil, errf(CodeExpired, 409, "邀请码已过期，请申请新的邀请码")
	}

	// 同一账号重复兑换：幂等返回已激活（权益仍有效时）。
	if c.UsedBy == accountID {
		sku, exp, active, qerr := latestInviteEntitlement(tx, accountID)
		if qerr != nil {
			return nil, errf(CodeInternal, 500, "读取权益失败：%v", qerr)
		}
		if active && exp > nowStr {
			return &Result{Code: c.Code, SKU: sku, BatchID: c.BatchID, BatchName: c.BatchName,
				Channel: c.Channel, Campaign: c.Campaign,
				Tier: s.tierOf(accountID), Days: DaysRemaining(exp, now),
				ExpiresAt: exp, AlreadyActive: true}, nil
		}
		msg := "该邀请码已在本账号兑换过"
		if exp != "" {
			msg += "，权益已于 " + exp[:10] + " 到期"
		}
		return nil, errf(CodeUsed, 409, msg+"；请申请新的邀请码")
	}
	if c.UsedBy != "" || (c.MaxUses > 0 && c.UsedCount >= c.MaxUses) {
		return nil, errf(CodeUsed, 409, "邀请码已被使用，请向管理员申请新的邀请码")
	}

	days := c.GrantDays
	if days <= 0 && c.SKU != "" {
		if item, ok := configcatalog.LoadCatalogSKU(s.DB, c.SKU); ok {
			days = item.PeriodDays
		}
	}
	if days <= 0 {
		days = g.PeriodDays
	}
	if days < 1 || days > 3650 {
		days = g.PeriodDays
	}
	// r49b：邀请权益叠加/续期——新权益从「now 与已有邀请权益到期时间取较晚者」起算，不清旧权益。
	base := now
	var latestExp string
	_ = tx.QueryRow(`SELECT COALESCE(expires_at,'') FROM entitlements
		WHERE account_id=? AND source='invite' AND COALESCE(expires_at,'')<>'' ORDER BY expires_at DESC LIMIT 1`,
		accountID).Scan(&latestExp)
	if latestExp != "" {
		if t, perr := time.Parse(time.RFC3339, latestExp); perr == nil && t.After(base) {
			base = t
		}
	}
	expires := base.Add(time.Duration(days) * 24 * time.Hour).Format(time.RFC3339)
	sku := g.EntitlementSKU(days)
	if c.SKU != "" {
		sku = c.SKU // r46b：按码绑定的 SKU 发放（entitlements.sku = sku_id）
	}

	// 条件更新：并发下只有一个请求能把 used_by 从空写成自己（一码一账号）。
	res, err := tx.Exec(`UPDATE invite_codes SET used_count=used_count+1, used_by=?, used_at=?
		WHERE REPLACE(UPPER(code),'-','')=? AND COALESCE(used_by,'')='' AND COALESCE(revoked_at,'')=''
		  AND used_count < max_uses`, accountID, nowStr, k)
	if err != nil {
		return nil, errf(CodeInternal, 500, "兑换失败：%v", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errf(CodeUsed, 409, "邀请码已被使用，请向管理员申请新的邀请码")
	}
	// r49b：邀请权益叠加，不重置/不减少；只 INSERT 新权益（付费/购买权益不动）。
	if _, err := tx.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES(?,?,?,'invite',1,?,?)`, randomID("ent_inv_"), accountID, sku, expires, nowStr); err != nil {
		return nil, errf(CodeInternal, 500, "写入权益失败：%v", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, errf(CodeInternal, 500, "兑换失败：%v", err)
	}
	return &Result{Code: c.Code, SKU: sku, BatchID: c.BatchID, BatchName: c.BatchName,
		Channel: c.Channel, Campaign: c.Campaign,
		Tier: s.tierOf(accountID), Days: days, ExpiresAt: expires}, nil
}

// tierOf 兑换后按 entitlements 解析层级（旧 gray → standard；brag SKU → brag）。
func (s *Service) tierOf(accountID string) string {
	if t, err := entitlements.New(s.DB).Tier(accountID); err == nil && t != "" {
		return t
	}
	return "standard"
}

// latestInviteEntitlement 最近一条邀请权益（type *sql.Tx 便于在兑换事务里读）。
func latestInviteEntitlement(q interface {
	QueryRow(string, ...any) *sql.Row
}, accountID string) (sku, expiresAt string, active bool, err error) {
	var exp string
	err = q.QueryRow(`SELECT sku, COALESCE(expires_at,'') FROM entitlements
		WHERE account_id=? AND source='invite' ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).
		Scan(&sku, &exp)
	if err == sql.ErrNoRows {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return sku, exp, exp > time.Now().UTC().Format(time.RFC3339), nil
}

// LatestInvite 最近一条邀请权益（任意状态；status 用 sql.DB）。
func (s *Service) LatestInvite(accountID string) (sku, expiresAt string, exists bool) {
	err := s.DB.QueryRow(`SELECT sku, COALESCE(expires_at,'') FROM entitlements
		WHERE account_id=? AND source='invite' ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).
		Scan(&sku, &expiresAt)
	if err != nil {
		return "", "", false
	}
	return sku, expiresAt, true
}
