package growthos

import (
	"database/sql"
	"errors"
	"strings"
)

/* ---------- DTO ---------- */

// CampaignInput 营销活动写入入参。
type CampaignInput struct {
	Name       string   `json:"name"`
	Goal       string   `json:"goal"`
	Audience   string   `json:"audience"`
	ChannelMix []string `json:"channel_mix"`
	StartAt    string   `json:"start_at"`
	EndAt      string   `json:"end_at"`
}

// Campaign 营销活动。
type Campaign struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Goal       string   `json:"goal"`
	Audience   string   `json:"audience"`
	Status     string   `json:"status"`
	ChannelMix []string `json:"channel_mix"`
	StartAt    string   `json:"start_at"`
	EndAt      string   `json:"end_at"`
	CreatedAt  string   `json:"created_at"`
}

const campaignColumns = `id, name, goal, audience, status, channel_mix_json, start_at, end_at, created_at`

func scanCampaign(sc rowScanner) (Campaign, error) {
	var c Campaign
	var mix string
	err := sc.Scan(&c.ID, &c.Name, &c.Goal, &c.Audience, &c.Status, &mix, &c.StartAt, &c.EndAt, &c.CreatedAt)
	if err != nil {
		return Campaign{}, err
	}
	c.ChannelMix = decodeStringSlice(mix)
	return c, nil
}

/* ---------- 写 ---------- */

// CreateCampaign 创建营销活动（默认 draft；时间入参归一为 UTC RFC3339）。
func (s *Service) CreateCampaign(in CampaignInput) (*Campaign, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, Err("BAD_REQUEST", "campaign name 必填")
	}
	start, err := normalizeTimeString(in.StartAt)
	if err != nil {
		return nil, Err("BAD_REQUEST", "start_at 不合法："+err.Error())
	}
	end, err := normalizeTimeString(in.EndAt)
	if err != nil {
		return nil, Err("BAD_REQUEST", "end_at 不合法："+err.Error())
	}
	if start != "" && end != "" && end < start {
		return nil, Err("BAD_REQUEST", "end_at 不能早于 start_at")
	}
	mix := in.ChannelMix
	if mix == nil {
		mix = []string{}
	}
	mixJSON, err := marshalJSON(mix)
	if err != nil {
		return nil, internalErr("创建 campaign", err)
	}
	id := newID("cmp")
	now := ts(s.now())
	if _, err := s.DB.Exec(`INSERT INTO campaigns(
		id, name, goal, audience, status, channel_mix_json, start_at, end_at, created_at, updated_at)
		VALUES(?,?,?,?, 'draft', ?,?,?,?,?)`,
		id, name, strings.TrimSpace(in.Goal), strings.TrimSpace(in.Audience), mixJSON, start, end, now, now); err != nil {
		return nil, internalErr("创建 campaign", err)
	}
	c, err := s.getCampaign(id)
	if err != nil {
		return nil, err
	}
	return c, nil
}

/* ---------- 读 ---------- */

// ListCampaigns 活动列表（按创建时间倒序，最多 200 条）。
func (s *Service) ListCampaigns() ([]Campaign, error) {
	rows, err := s.DB.Query(`SELECT ` + campaignColumns + ` FROM campaigns ORDER BY created_at DESC, id DESC LIMIT 200`)
	if err != nil {
		return nil, internalErr("查询 campaign", err)
	}
	defer rows.Close()
	out := []Campaign{}
	for rows.Next() {
		c, err := scanCampaign(rows)
		if err != nil {
			return nil, internalErr("查询 campaign", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, internalErr("查询 campaign", err)
	}
	return out, nil
}

func (s *Service) getCampaign(id string) (*Campaign, error) {
	c, err := scanCampaign(s.DB.QueryRow(`SELECT `+campaignColumns+` FROM campaigns WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, Err("NOT_FOUND", "campaign 不存在")
	}
	if err != nil {
		return nil, internalErr("读取 campaign", err)
	}
	return &c, nil
}
