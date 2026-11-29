// experiments.go — A/B 实验：创建/变体/持久分配/holdout/低样本不宣布 winner（12 §6）。
package admin2

import (
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
)

// Variant 实验变体。
type Variant struct {
	Key       string         `json:"key"`
	Name      string         `json:"name"`
	Payload   map[string]any `json:"payload"`
	Weight    int            `json:"weight"`
	IsControl bool           `json:"is_control"`
}

// Experiment 实验。
type Experiment struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Hypothesis    string    `json:"hypothesis"`
	Unit          string    `json:"unit"` // contact|account|campaign
	Status        string    `json:"status"`
	PrimaryMetric string    `json:"primary_metric"`
	Guardrails    []string  `json:"guardrails"`
	MinSample     int       `json:"min_sample"`
	HoldoutPct    int       `json:"holdout_pct"`
	Variants      []Variant `json:"variants"`
	CreatedAt     string    `json:"created_at"`
	UpdatedAt     string    `json:"updated_at"`
}

// VariantResult 单变体结果。
type VariantResult struct {
	Key         string  `json:"key"`
	Name        string  `json:"name"`
	Exposures   int     `json:"exposures"`
	Conversions int     `json:"conversions"`
	Rate        float64 `json:"rate_pct"`
	LiftPct     float64 `json:"lift_pct"`
	PValue      float64 `json:"p_value"`
	IsWinner    bool    `json:"is_winner"`
}

// ExperimentResult 实验结果包。
type ExperimentResult struct {
	ExperimentID  string          `json:"experiment_id"`
	Status        string          `json:"status"`
	MinSample     int             `json:"min_sample"`
	Variants      []VariantResult `json:"variants"`
	Winner        string          `json:"winner"`
	Decision      string          `json:"decision"` // no_winner|winner_declared|insufficient_sample
	Note          string          `json:"note"`
	GuardrailNote string          `json:"guardrail_note"`
}

// SeedExperiments 建 1 个示例实验（幂等）。
func (s *Service) SeedExperiments() (int, error) {
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM experiments`).Scan(&n); err != nil {
		return 0, err
	}
	if n > 0 {
		return 0, nil
	}
	exp, err := s.CreateExperiment(Experiment{
		Name:          "Student Home CTA 文案 A/B",
		Hypothesis:    "「10 秒就够」比「记一条证据」更能降低首条记录门槛",
		Unit:          "account",
		PrimaryMetric: "student.brag_created_rate",
		Guardrails:    []string{"退订率", "7 日留存"},
		MinSample:     100,
		HoldoutPct:    0,
		Variants: []Variant{
			{Key: "A", Name: "control", Payload: map[string]any{"cta": "记一条证据"}, Weight: 50, IsControl: true},
			{Key: "B", Name: "treatment", Payload: map[string]any{"cta": "10 秒记一条"}, Weight: 50},
		},
	})
	if err != nil {
		return 0, err
	}
	_, _ = s.DB.Exec(`UPDATE experiments SET status='running' WHERE id=?`, exp.ID)
	return 1, nil
}

// CreateExperiment 创建实验（含变体）。
func (s *Service) CreateExperiment(e Experiment) (*Experiment, error) {
	if e.Name == "" {
		return nil, Err("BAD_REQUEST", "name 必填")
	}
	if len(e.Variants) < 2 {
		return nil, Err("BAD_REQUEST", "至少 2 个变体（含 control）")
	}
	if e.Unit == "" {
		e.Unit = "contact"
	}
	if e.MinSample <= 0 {
		e.MinSample = 100
	}
	if e.HoldoutPct < 0 || e.HoldoutPct > 50 {
		return nil, Err("BAD_REQUEST", "holdout_pct 必须在 0–50")
	}
	if e.Status == "" {
		e.Status = "draft"
	}
	now := s.nowStr()
	if e.ID == "" {
		e.ID = newID("exp_")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	gr, _ := json.Marshal(e.Guardrails)
	if _, err := tx.Exec(`INSERT INTO experiments
		(id,name,hypothesis,unit,status,primary_metric,guardrails_json,min_sample,holdout_pct,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		e.ID, e.Name, e.Hypothesis, e.Unit, e.Status, e.PrimaryMetric, string(gr), e.MinSample, e.HoldoutPct, now, now); err != nil {
		return nil, err
	}
	for _, v := range e.Variants {
		if v.Key == "" {
			return nil, Err("BAD_REQUEST", "variant key 必填")
		}
		if v.Weight <= 0 {
			v.Weight = 50
		}
		payload, _ := json.Marshal(v.Payload)
		ctl := 0
		if v.IsControl {
			ctl = 1
		}
		if _, err := tx.Exec(`INSERT INTO experiment_variants
			(id,experiment_id,variant_key,name,payload_json,weight,is_control,created_at)
			VALUES(?,?,?,?,?,?,?,?)`, newID("var_"), e.ID, v.Key, v.Name, string(payload), v.Weight, ctl, now); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetExperiment(e.ID)
}

// GetExperiment 读实验。
func (s *Service) GetExperiment(id string) (*Experiment, error) {
	var e Experiment
	var gr string
	err := s.DB.QueryRow(`SELECT id,name,hypothesis,unit,status,primary_metric,guardrails_json,min_sample,
		holdout_pct,created_at,updated_at FROM experiments WHERE id=?`, id).
		Scan(&e.ID, &e.Name, &e.Hypothesis, &e.Unit, &e.Status, &e.PrimaryMetric, &gr, &e.MinSample,
			&e.HoldoutPct, &e.CreatedAt, &e.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, Err("NOT_FOUND", "实验不存在")
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(gr), &e.Guardrails)
	rows, err := s.DB.Query(`SELECT variant_key,name,payload_json,weight,is_control FROM experiment_variants
		WHERE experiment_id=? ORDER BY variant_key`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	e.Variants = []Variant{}
	for rows.Next() {
		var v Variant
		var payload string
		var ctl int
		if err := rows.Scan(&v.Key, &v.Name, &payload, &v.Weight, &ctl); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(payload), &v.Payload)
		v.IsControl = ctl == 1
		e.Variants = append(e.Variants, v)
	}
	return &e, rows.Err()
}

// ListExperiments 列表。
func (s *Service) ListExperiments() ([]Experiment, error) {
	rows, err := s.DB.Query(`SELECT id FROM experiments ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := []Experiment{}
	for _, id := range ids {
		if e, err := s.GetExperiment(id); err == nil && e != nil {
			out = append(out, *e)
		}
	}
	return out, nil
}

// SetStatus 改状态（draft|running|paused|ended）。
func (s *Service) SetStatus(id, status string) (*Experiment, error) {
	switch status {
	case "draft", "running", "paused", "ended":
	default:
		return nil, Err("BAD_REQUEST", "status 只能是 draft|running|paused|ended")
	}
	if _, err := s.DB.Exec(`UPDATE experiments SET status=?,updated_at=? WHERE id=?`, status, s.nowStr(), id); err != nil {
		return nil, err
	}
	return s.GetExperiment(id)
}

// Assign 持久化分配（同一 unit 永远同一变体；holdout 返回 "holdout"）。
func (s *Service) Assign(experimentID, unitID string) (string, error) {
	if unitID == "" {
		return "", Err("BAD_REQUEST", "unit_id 不能为空")
	}
	e, err := s.GetExperiment(experimentID)
	if err != nil {
		return "", err
	}
	var existing string
	err = s.DB.QueryRow(`SELECT variant_key FROM experiment_assignments WHERE experiment_id=? AND unit_id=?`,
		experimentID, unitID).Scan(&existing)
	if err == nil && existing != "" {
		return existing, nil
	}
	key := pickVariant(e, unitID)
	if _, err := s.DB.Exec(`INSERT INTO experiment_assignments (id,experiment_id,unit_id,variant_key,assigned_at)
		VALUES(?,?,?,?,?) ON CONFLICT(experiment_id,unit_id) DO NOTHING`,
		newID("asg_"), experimentID, unitID, key, s.nowStr()); err != nil {
		return "", err
	}
	// 读回（并发下以库为准）
	_ = s.DB.QueryRow(`SELECT variant_key FROM experiment_assignments WHERE experiment_id=? AND unit_id=?`,
		experimentID, unitID).Scan(&existing)
	if existing == "" {
		return key, nil
	}
	return existing, nil
}

// pickVariant 确定性分配：holdout 先判，剩余按权重。
func pickVariant(e *Experiment, unitID string) string {
	h := sha256.Sum256([]byte("exp|" + e.ID + "|" + unitID))
	bucket := int(binary.BigEndian.Uint32(h[:4]) % 100)
	if e.HoldoutPct > 0 && bucket < e.HoldoutPct {
		return "holdout"
	}
	total := 0
	for _, v := range e.Variants {
		total += v.Weight
	}
	if total <= 0 {
		return "A"
	}
	pos := (bucket - e.HoldoutPct) % total
	if pos < 0 {
		pos = 0
	}
	for _, v := range e.Variants {
		if pos < v.Weight {
			return v.Key
		}
		pos -= v.Weight
	}
	return e.Variants[0].Key
}

// TrackExposure 记录曝光（分配 + growth_attribution 事件）。
func (s *Service) TrackExposure(experimentID, unitID, subjectKind string) (string, error) {
	key, err := s.Assign(experimentID, unitID)
	if err != nil {
		return "", err
	}
	if key == "holdout" {
		return key, nil
	}
	if subjectKind == "" {
		subjectKind = "account"
	}
	_, err = s.DB.Exec(`INSERT INTO growth_attribution
		(id,subject_id,subject_kind,channel,campaign,utm_source,utm_medium,utm_content,referral_code,event,created_at)
		VALUES(?,?,?,'experiment',?,'admin','experiment',?,'','experiment_exposure',?)`,
		newID("ga_"), unitID, subjectKind, experimentID, key, s.nowStr())
	return key, err
}

// TrackConversion 记录转化（同一 unit 只记一次）。
func (s *Service) TrackConversion(experimentID, unitID, metric string) error {
	key, err := s.Assign(experimentID, unitID)
	if err != nil {
		return err
	}
	if key == "holdout" {
		return nil
	}
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM growth_attribution WHERE campaign=? AND subject_id=? AND event='experiment_convert'`,
		experimentID, unitID).Scan(&n)
	if n > 0 {
		return nil
	}
	_, err = s.DB.Exec(`INSERT INTO growth_attribution
		(id,subject_id,subject_kind,channel,campaign,utm_source,utm_medium,utm_content,referral_code,event,created_at)
		VALUES(?,?,'account','experiment',?,'admin','experiment',?,'','experiment_convert',?)`,
		newID("ga_"), unitID, experimentID, key, metric, s.nowStr())
	return err
}

// Results 统计（两比例 z 检验；低样本不宣布 winner）。
func (s *Service) Results(experimentID string) (*ExperimentResult, error) {
	e, err := s.GetExperiment(experimentID)
	if err != nil {
		return nil, err
	}
	out := &ExperimentResult{ExperimentID: e.ID, Status: e.Status, MinSample: e.MinSample, Variants: []VariantResult{}}
	var control *VariantResult
	for i := range e.Variants {
		v := e.Variants[i]
		res := VariantResult{Key: v.Key, Name: v.Name}
		_ = s.DB.QueryRow(`SELECT COUNT(DISTINCT subject_id) FROM growth_attribution
			WHERE campaign=? AND event='experiment_exposure' AND utm_content=?`, e.ID, v.Key).Scan(&res.Exposures)
		_ = s.DB.QueryRow(`SELECT COUNT(DISTINCT subject_id) FROM growth_attribution
			WHERE campaign=? AND event='experiment_convert' AND utm_content=?`, e.ID, v.Key).Scan(&res.Conversions)
		if res.Exposures > 0 {
			res.Rate = round4(float64(res.Conversions) * 100 / float64(res.Exposures))
		}
		out.Variants = append(out.Variants, res)
	}
	// control = 首个 is_control，否则 A
	ctlIdx := 0
	for i, v := range e.Variants {
		if v.IsControl {
			ctlIdx = i
			break
		}
	}
	control = &out.Variants[ctlIdx]
	insufficient := false
	for i := range out.Variants {
		vr := &out.Variants[i]
		if vr.Exposures < e.MinSample {
			insufficient = true
		}
		if i != ctlIdx && control.Exposures > 0 && vr.Exposures > 0 {
			if control.Rate > 0 {
				vr.LiftPct = round4((vr.Rate - control.Rate) / control.Rate * 100)
			}
			vr.PValue = round4(twoProportionP(control.Conversions, control.Exposures, vr.Conversions, vr.Exposures))
		}
	}
	best := -1
	for i := range out.Variants {
		if i == ctlIdx {
			continue
		}
		vr := out.Variants[i]
		// 注意：PValue 用于展示时已四舍五入到 4 位，极小 p 会变成 0——
		// 判定不能要求 p>0，否则「强显著」反而判不出 winner。
		if vr.LiftPct > 0 && vr.PValue < 0.05 && !insufficient {
			if best < 0 || vr.LiftPct > out.Variants[best].LiftPct {
				best = i
			}
		}
	}
	switch {
	case insufficient:
		out.Decision = "insufficient_sample"
		out.Note = fmt.Sprintf("样本不足（每组需 ≥%d 次曝光）：不宣布 winner，继续观察。", e.MinSample)
	case best >= 0:
		out.Variants[best].IsWinner = true
		out.Winner = out.Variants[best].Key
		out.Decision = "winner_declared"
		out.Note = fmt.Sprintf("winner=%s（lift %.2f%%，p=%.4f）；宣布前请确认护栏指标未恶化。",
			out.Variants[best].Key, out.Variants[best].LiftPct, out.Variants[best].PValue)
	default:
		out.Decision = "no_winner"
		out.Note = "差异不显著（p≥0.05 或无正向提升）：保持原方案，不做全量切换。"
	}
	out.GuardrailNote = "护栏：" + joinStr(e.Guardrails) + "；任一护栏显著恶化 → 自动停止并回滚。"
	return out, nil
}

// twoProportionP 双尾两比例 z 检验的 p 值（正态近似）。
func twoProportionP(c1, n1, c2, n2 int) float64 {
	if n1 == 0 || n2 == 0 {
		return 1
	}
	p1 := float64(c1) / float64(n1)
	p2 := float64(c2) / float64(n2)
	pp := float64(c1+c2) / float64(n1+n2)
	se := math.Sqrt(pp * (1 - pp) * (1/float64(n1) + 1/float64(n2)))
	if se == 0 {
		return 1
	}
	z := math.Abs(p2-p1) / se
	return math.Erfc(z / math.Sqrt2) // 双尾
}

func joinStr(list []string) string {
	if len(list) == 0 {
		return "（未设置）"
	}
	out := ""
	for i, s := range list {
		if i > 0 {
			out += "、"
		}
		out += s
	}
	return out
}
