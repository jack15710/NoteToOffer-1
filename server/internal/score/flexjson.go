// flexjson.go — v9.15.2：ScoreCard 数值字段容错反序列化。
// 真实测试发现 glm-5.3 会把 total/score 输出成字符串（"78"），严格 float64 直接导致整份 S11 失败。
// 这里只做类型容错（number | numeric string），业务校验（求和/逐字引文/维度齐全）仍由 ValidateScoreCard 把闸。
package score

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

func flexFloat(raw json.RawMessage) (float64, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0, nil
	}
	if s[0] == '"' {
		var str string
		if err := json.Unmarshal(raw, &str); err != nil {
			return 0, err
		}
		str = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(str, "分"), "%"))
		if str == "" {
			return 0, nil
		}
		return strconv.ParseFloat(str, 64)
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil {
		return 0, err
	}
	return f, nil
}

func flexInt(raw json.RawMessage) (int, error) {
	f, err := flexFloat(raw)
	if err != nil {
		return 0, err
	}
	return int(f), nil
}

// UnmarshalJSON 容错：total 允许 78 | "78" | "78分"。
func (s *ScoreCard) UnmarshalJSON(b []byte) error {
	var aux struct {
		Total      json.RawMessage `json:"total"`
		Dimensions []Dim           `json:"dimensions"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	f, err := flexFloat(aux.Total)
	if err != nil {
		return fmt.Errorf("score_card.total: %w", err)
	}
	s.Total = f
	s.Dimensions = aux.Dimensions
	return nil
}

// UnmarshalJSON 容错：max/score 允许 number 或 numeric string。
func (d *Dim) UnmarshalJSON(b []byte) error {
	var aux struct {
		Name  string          `json:"name"`
		Max   json.RawMessage `json:"max"`
		Score json.RawMessage `json:"score"`
		Items []Item          `json:"items"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	mx, err := flexInt(aux.Max)
	if err != nil {
		return fmt.Errorf("dim.max: %w", err)
	}
	sc, err := flexInt(aux.Score)
	if err != nil {
		return fmt.Errorf("dim.score: %w", err)
	}
	d.Name, d.Max, d.Score, d.Items = aux.Name, mx, sc, aux.Items
	return nil
}

// UnmarshalJSON 容错：points 允许 number 或 numeric string。
func (it *Item) UnmarshalJSON(b []byte) error {
	var aux struct {
		Quote  string          `json:"quote"`
		Type   string          `json:"type"`
		Reason string          `json:"reason"`
		Points json.RawMessage `json:"points"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	p, err := flexInt(aux.Points)
	if err != nil {
		return fmt.Errorf("item.points: %w", err)
	}
	it.Quote, it.Type, it.Reason, it.Points = aux.Quote, aux.Type, aux.Reason, p
	return nil
}

// 保留 bytes import 供未来校验；当前用于避免空实现误删（无副作用）。
var _ = bytes.Equal
