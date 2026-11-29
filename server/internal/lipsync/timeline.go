// timeline.go - timeline v1 JSON (spec §2.2) + sidecar I/O + the wav PCM
// envelope reader (§3.6). The sidecar rides the TTS cache as <key>.tl.json
// and is served at /audio/tts/{key}.wav.tl (mirroring the beta3.5 .vis
// sidecar route).
package lipsync

import (
	"encoding/binary"
	"encoding/json"
	"os"
)

// tlEvent is one timeline event. Frame events carry the target anchor's
// weights (the spec's v2 forward-compat channel: parametric-mouth clients
// and future morph renderers consume them; dumb players ignore them).
// Unknown fields/event types MUST be ignored by every client (§2.2 hard
// requirement).
type tlEvent struct {
	TMs    int    `json:"t_ms"`
	Frame  string `json:"frame,omitempty"`
	Cmd    string `json:"cmd,omitempty"`
	FadeMs int    `json:"fade_ms"`
	W      W6     `json:"weights,omitempty"`
}

// IdleCfg is the idle loop suggestion (§2.2).
type IdleCfg struct {
	Loop   []string `json:"loop"`
	StepMs int      `json:"step_ms"`
}

// SwayCfg / BreathCfg are the GPU micro-motion suggestions (§5.2): the web
// client implements its own canvas-morph equivalents (owner-validated in
// beta3.6); the Swift reference player implements these literally.
type SwayCfg struct {
	Enabled   bool    `json:"enabled"`
	RotateDeg float64 `json:"rotate_deg"`
	PeriodS   float64 `json:"period_s"`
	Center    []int   `json:"center"`
}

type BreathCfg struct {
	Enabled bool    `json:"enabled"`
	Scale   float64 `json:"scale"`
	PeriodS float64 `json:"period_s"`
	Anchor  string  `json:"anchor"`
}

// Timeline is the sidecar document.
type Timeline struct {
	Version    string    `json:"version"`
	Fps        int       `json:"fps"`
	DurationMs int       `json:"duration_ms"`
	Events     []tlEvent `json:"events"`
	Idle       IdleCfg   `json:"idle"`
	Sway       SwayCfg   `json:"sway"`
	Breath     BreathCfg `json:"breath"`
	Meta       Meta      `json:"meta"`
}

// Meta carries provenance (client sanity checks + cache generation).
type Meta struct {
	Dur      float64 `json:"dur"` // seconds, whole clip
	Onset    float64 `json:"onset"`
	End      float64 `json:"end"`
	Lang     string  `json:"lang"`
	Source   string  `json:"source"` // "pinyin" | "latin" | "envelope"
	Pipeline string  `json:"pipeline"`
}

// PipelineVer names this timeline generation (bump to force sidecar
// rebuilds; timeline rebuilds cost nothing - no TTS re-synthesis).
const PipelineVer = "ls-v1"

// BuildTimeline is the whole server pipeline (§3.3 -> §3.7): text + wav ->
// timeline v1. durSec/onset/end come from the beta3.10 audible-span
// measurement (WavAudibleSpan in the viseme package). An empty Timeline
// (no events) means "no sidecar" - the client degrades to the amplitude
// path, which is inherently aligned (spec §3.6 degrade mode).
func BuildTimeline(text string, durSec, onset, end float64, wavPath string) Timeline {
	if durSec <= 0 {
		return Timeline{}
	}
	raw := g2p(text)
	if len(raw) == 0 {
		return Timeline{}
	}
	phns := placeSegs(raw, onset, end)
	if phns == nil {
		return Timeline{}
	}
	lang := "zh"
	source := "pinyin"
	hasCJK := false
	for _, r := range text {
		if isCJK(r) {
			hasCJK = true
			break
		}
	}
	if !hasCJK {
		lang, source = "en", "latin"
	}
	// §3.4 + §3.5
	target := func(t float64) W6 { return targetAt(phns, t) }
	frames := smooth(target, phns[0].t0, end)
	if len(frames) < 2 {
		return Timeline{}
	}
	// §3.6 energy modulation from the real PCM
	env, _ := readEnvelope(wavPath, onset, end)
	modulate(frames, env)
	// §3.7 export
	evts := export(frames, env)
	if len(evts) < 2 {
		return Timeline{}
	}
	return Timeline{
		Version:    "1.0",
		Fps:        fps,
		DurationMs: int(durSec * 1000),
		Events:     evts,
		Idle:       IdleCfg{Loop: IdleLoop, StepMs: IdleStepMs},
		Sway:       SwayCfg{Enabled: true, RotateDeg: 0.16, PeriodS: 4.7, Center: []int{512, 737}},
		Breath:     BreathCfg{Enabled: true, Scale: 0.0022, PeriodS: 3.2, Anchor: "bottom"},
		Meta:       Meta{Dur: durSec, Onset: onset, End: end, Lang: lang, Source: source, Pipeline: PipelineVer},
	}
}

// WriteSidecar renders the timeline JSON to path (no-op on empty timeline:
// absence = client degrades gracefully, same contract as the .vis sidecar).
func WriteSidecar(path string, tl Timeline) error {
	if len(tl.Events) == 0 {
		return nil
	}
	b, err := json.Marshal(tl)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// ReadSidecar loads a previously written timeline (nil when absent/invalid
// or from an older pipeline generation - callers rebuild cheaply).
func ReadSidecar(path string) *Timeline {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var tl Timeline
	if json.Unmarshal(b, &tl) != nil || len(tl.Events) < 2 || tl.Meta.Dur <= 0 {
		return nil
	}
	if tl.Meta.Pipeline != PipelineVer {
		return nil // stale generation: rebuild (no TTS cost)
	}
	return &tl
}

// readEnvelope computes the §3.6 RMS envelope from a 16-bit PCM wav:
// 20ms windows, p95 normalization over ACTIVE windows (peak >= 2.8% FS or
// >= 5% of clip peak - the beta3.10 activity rule, reused so silent
// sections read as 0 rather than noise-floor).
func readEnvelope(path string, onset, end float64) (*envelope, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) < 44 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, os.ErrInvalid
	}
	sampleRate, channels, bits := 0, 0, 0
	var data []byte
	off := 12
	for off+8 <= len(b) {
		id := string(b[off : off+4])
		sz := int(binary.LittleEndian.Uint32(b[off+4 : off+8]))
		if sz < 0 || off+8+sz > len(b) {
			if id == "data" {
				data = b[off+8:]
			}
			break
		}
		body := b[off+8 : off+8+sz]
		if id == "fmt " && len(body) >= 16 {
			channels = int(binary.LittleEndian.Uint16(body[2:4]))
			sampleRate = int(binary.LittleEndian.Uint32(body[4:8]))
			bits = int(binary.LittleEndian.Uint16(body[14:16]))
		} else if id == "data" {
			data = body
		}
		off += 8 + sz
		if sz%2 == 1 {
			off++
		}
	}
	if sampleRate <= 0 || channels <= 0 || bits != 16 || len(data) < 4 {
		return nil, os.ErrInvalid
	}
	frames := len(data) / (2 * channels)
	dur := float64(frames) / float64(sampleRate)
	if dur <= 0 {
		return nil, os.ErrInvalid
	}
	win := sampleRate / 50 // 20ms
	if win < 1 {
		win = 1
	}
	nWin := (frames + win - 1) / win
	rms := make([]float64, nWin)
	var peak float64
	for i := 0; i < nWin; i++ {
		start := i * win
		stop := start + win
		if stop > frames {
			stop = frames
		}
		var sum float64
		var n int
		for f := start; f < stop; f++ {
			for c := 0; c < channels; c++ {
				s := int16(binary.LittleEndian.Uint16(data[(f*channels+c)*2:]))
				sum += float64(s) * float64(s)
				n++
			}
		}
		if n > 0 {
			rms[i] = sqrt(sum / float64(n))
			if rms[i] > peak {
				peak = rms[i]
			}
		}
	}
	thr := 900.0 // ~2.8% FS (32767*0.028)
	if r := peak * 0.05; r > thr {
		thr = r
	}
	if peak <= thr {
		return nil, os.ErrInvalid // essentially silent clip
	}
	// p95 over active windows
	var act []float64
	for _, v := range rms {
		if v >= thr {
			act = append(act, v)
		}
	}
	if len(act) == 0 {
		return nil, os.ErrInvalid
	}
	sortFloats(act)
	p95 := act[int(float64(len(act)-1)*0.95)]
	if p95 <= 0 {
		p95 = peak
	}
	return &envelope{sr: sampleRate, win: win, rms: rms, p95: p95, t0: 0, t1: dur}, nil
}

func sortFloats(a []float64) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}
