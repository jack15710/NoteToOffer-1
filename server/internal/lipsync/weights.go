// Package lipsync is the beta4.0 interviewer mouth-animation engine,
// implemented to the spec《口型动画系统_技术规格书_v1》.
//
// Pipeline (spec §3):
//   text --G2P--> phoneme events [(t0,t1,weights)]  (pinyin for zh,
//   digraph-aware latin heuristic for en; durations from phoneme priors,
//   allocated proportionally over the clip's AUDIBLE span)
//     -> §3.4 coarticulation (135ms sliding window, triangular x inherent
//        energy, 100ms round/wide lookahead, bilabial lock)
//     -> §3.5 asymmetric FIRST-ORDER exponential smoothing (tau_open 55ms,
//        tau_close 32ms, |open|<0.08 -> 0 snap)  [ADR-07: no second-order]
//     -> §3.6 energy modulation (RMS envelope, 20ms windows, p95-normalized;
//        open *= 0.55 + 0.45*env)
//     -> §3.7 timeline exporter (nearest canonical anchor, hysteresis 0.08,
//        min-hold 100ms/60ms, single-hop <= 0.35 with intermediate frame
//        chains, fade_ms = 40 + 60*dist, idle events >= 400ms silence)
//   -> timeline v1 JSON (spec §2.2): frame events carry the target anchor's
//   weights (the spec's v2 forward-compat channel, shipped alongside the
//   frame events so parametric-mouth clients can consume the same sidecar).
//
// Deviations from the letter of the spec (documented in
// docs/lipsync/口型动画系统-实施方案.md):
//   1. The timeline is exported against ONE canonical 15-anchor frame space
//      (spec §4.2) and is NOT part of the per-asset-pack cache key (spec
//      §2.1 would fragment the TTS cache across the 17 portraits x 3 styles;
//      the product's economics require a shared cache). Clients remap
//      canonical frame ids onto their own pack via the manifest's declared
//      anchor weights (nearest-anchor) - a static table lookup, still a dumb
//      player. Frame ids missing from a pack remap instead of being skipped
//      (stricter than the spec's tolerance rule, visually strictly better).
//   2. The vendor TTS gives no word timestamps: phoneme timing uses the
//      spec-sanctioned proportional-duration prior (§3.2 "初版足够") over
//      the measured audible span, then the coarticulation/smoothing stack
//      shapes the motion. CMU-dict / neural G2P remain the documented
//      upgrade point for en.
//   3. The sparse canonical space has a few unavoidable hops slightly above
//      0.35 (round-axis entry ~0.39); the path planner minimizes the max
//      hop and caps fade at 100ms there (the mush risk the 0.35 rule guards
//      against comes from LONG double-exposures; 63-100ms crossfades between
//      same-face neighbor frames were owner-validated in beta3.9).
package lipsync

import (
	"strings"
	"unicode"

	"github.com/mozillazg/go-pinyin"
)

// W6 is the 6-axis mouth-shape weight vector (spec §3.3).
type W6 struct {
	Open   float64 `json:"open"`
	Round  float64 `json:"round"`
	Wide   float64 `json:"wide"`
	Teeth  float64 `json:"teeth"`
	Tongue float64 `json:"tongue"`
	Press  float64 `json:"press"`
}

func (a W6) dist(b W6) float64 {
	d := a.Open - b.Open
	s := d * d
	d = a.Round - b.Round
	s += d * d
	d = a.Wide - b.Wide
	s += d * d
	d = a.Teeth - b.Teeth
	s += d * d
	d = a.Tongue - b.Tongue
	s += d * d
	d = a.Press - b.Press
	s += d * d
	return sqrt(s)
}

// The zh viseme table (spec §3.3, 普通话视位表 seed values).
var (
	zhRest     = W6{}                                                 // 停顿
	zhBilab    = W6{Press: 1.0}                                       // b p m 闭唇
	zhLabiod   = W6{Open: 0.10, Wide: 0.2, Teeth: 0.4, Press: 0.6}    // f 唇齿
	zhBigOpen  = W6{Open: 0.85, Teeth: 0.3, Tongue: 0.2}              // a 大开
	zhMidOpen  = W6{Open: 0.40, Wide: 0.3, Teeth: 0.3, Tongue: 0.2}   // e 中开
	zhHalfRnd  = W6{Open: 0.45, Round: 0.85, Tongue: 0.1}             // o 半圆
	zhFullRnd  = W6{Open: 0.25, Round: 1.0}                           // u w 全圆
	zhPucker   = W6{Open: 0.20, Round: 0.90, Wide: 0.1}               // ü 撮口
	zhSpread   = W6{Open: 0.20, Wide: 0.85, Teeth: 0.5}               // i y 展宽扁
	zhTip      = W6{Open: 0.25, Teeth: 0.3, Tongue: 0.5}              // d t n l 舌尖
	zhBlade    = W6{Open: 0.25, Wide: 0.5, Teeth: 0.6, Tongue: 0.2}   // j q x 舌面
	zhRetro    = W6{Open: 0.30, Round: 0.3, Teeth: 0.2, Tongue: 0.4}  // zh ch sh r 卷舌
	zhSib      = W6{Open: 0.20, Wide: 0.5, Teeth: 0.7, Tongue: 0.1}   // z c s 齿擦
	zhVelar    = W6{Open: 0.35}                                       // g k h ng 舌根
	zhRColored = W6{Open: 0.35, Round: 0.2, Teeth: 0.2, Tongue: 0.5}  // er 儿化
)

// The en viseme table (spec §3.3, ARPAbet -> viseme seed values).
var (
	enBilab    = W6{Press: 1.0}                                      // M B P
	enLabiod   = W6{Open: 0.10, Wide: 0.2, Teeth: 0.4, Press: 0.6}   // F V
	enBigOpen  = W6{Open: 0.85, Teeth: 0.3, Tongue: 0.2}             // AA AE AH
	enMidOpen  = W6{Open: 0.45, Wide: 0.5, Teeth: 0.4}               // EH AY
	enHalfRnd  = W6{Open: 0.50, Round: 0.80, Tongue: 0.1}            // AO
	enFullRnd  = W6{Open: 0.30, Round: 0.95}                         // OW UW W
	enShortRnd = W6{Open: 0.35, Round: 0.70}                         // UH
	enSpread   = W6{Open: 0.20, Wide: 0.90, Teeth: 0.7}              // IY Y
	enTip      = W6{Open: 0.25, Teeth: 0.3, Tongue: 0.5}             // T D N L TH DH
	enSib      = W6{Open: 0.15, Wide: 0.6, Teeth: 0.7}               // S Z
	enPal      = W6{Open: 0.25, Round: 0.4, Teeth: 0.2, Tongue: 0.2} // SH ZH CH JH
	enRetro    = W6{Open: 0.30, Round: 0.35, Teeth: 0.2, Tongue: 0.3} // R ER
	enVelar    = W6{Open: 0.35}                                      // K G NG
)

// rawSeg is one G2P segment with a RELATIVE duration weight (unitless;
// the engine scales the stream onto the audible span). Rests carry their
// punctuation weight; speech segs carry phoneme-prior durations.
type rawSeg struct {
	w      W6
	energy float64 // inherent loudness prior (§3.4 window weight factor)
	dur    float64 // relative duration
	rest   bool
	bilab  bool // press >= 0.9 (b/p/m): locked full closure (§3.4)
}

// isCJK / pinyinArgs mirror the beta3.5 helpers.
var pinyinArgs = pinyin.Args{Style: pinyin.Normal}

func isCJK(r rune) bool { return unicode.Is(unicode.Han, r) }

func isPunct(r rune) bool {
	return strings.ContainsRune("，。！？；：、,.!?;:…—～·\n\r\t", r) || unicode.IsSpace(r)
}

// punctWeight: how much REST a punctuation mark buys (relative weights,
// scaled later against speech time). Sentence-final punctuation rests
// longer - the interviewer visibly lands the sentence.
func punctWeight(r rune) float64 {
	switch r {
	case '。', '！', '？', '!', '?', '\n':
		return 2.6
	case '，', ',', '；', ';', '：', ':', '…', '—':
		return 1.8
	default:
		return 1.0
	}
}

// zhFinalViseme maps one toneless pinyin final onto the viseme sequence it
// reads as. Diphthongs return TWO stages with the transition at 60% of the
// final's span (spec §3.3 双元音处理); nasal codas settle onto the velar
// shape like the spec's 舌根 row.
func zhFinalViseme(final string) (a, b W6, twoStage bool) {
	f := strings.ToLower(final)
	switch {
	case f == "ai" || f == "iai":
		return zhBigOpen, zhSpread, true // ai = 大开 -> 展宽
	case f == "ao" || f == "iao":
		return zhBigOpen, zhFullRnd, true // ao = 大开 -> 全圆
	case f == "ou" || f == "iou" || f == "iu":
		return zhHalfRnd, zhFullRnd, true // ou = 半圆 -> 全圆
	case f == "ei" || f == "uei" || f == "ui":
		return zhMidOpen, zhSpread, true // ei = 中开 -> 展宽
	case f == "ie" || f == "ve" || f == "ue":
		return zhMidOpen, zhPucker, true // ie/üe: mid-open settling to pucker
	case strings.HasPrefix(f, "a"):
		if strings.HasSuffix(f, "n") || strings.HasSuffix(f, "ng") {
			return zhBigOpen, zhVelar, true // an/ang: open then velar settle
		}
		return zhBigOpen, zhRest, false
	case strings.HasPrefix(f, "o"):
		return zhHalfRnd, zhRest, false
	case strings.HasPrefix(f, "e"):
		return zhMidOpen, zhRest, false
	case strings.HasPrefix(f, "i"):
		return zhSpread, zhRest, false
	case strings.HasPrefix(f, "u") || strings.HasPrefix(f, "w"):
		return zhFullRnd, zhRest, false
	case strings.HasPrefix(f, "v") || strings.HasPrefix(f, "ü"):
		return zhPucker, zhRest, false
	case strings.HasPrefix(f, "er") || f == "r":
		return zhRColored, zhRest, false
	case f == "":
		return zhTip, zhRest, false // syllabic consonant fallback
	default:
		return zhMidOpen, zhRest, false
	}
}

// zhInitialViseme: the INITIAL's shaping contribution, spliced before the
// final with its own duration share (b/p/m close the lips, f bites; the
// spec's consonant rows for the rest).
func zhInitialViseme(initial string) (W6, float64) {
	switch initial {
	case "b", "p", "m":
		return zhBilab, 0.30
	case "f":
		return zhLabiod, 0.30
	case "d", "t", "n", "l":
		return zhTip, 0.18
	case "j", "q", "x":
		return zhBlade, 0.22
	case "zh", "ch", "sh", "r":
		return zhRetro, 0.22
	case "z", "c", "s":
		return zhSib, 0.22
	case "g", "k", "h":
		return zhVelar, 0.18
	default:
		return zhRest, 0
	}
}

// splitPinyin splits a toneless pinyin syllable into initial + final.
func splitPinyin(s string) (string, string) {
	for _, ini := range []string{"zh", "ch", "sh"} {
		if strings.HasPrefix(s, ini) {
			return ini, s[len(ini):]
		}
	}
	const vowels = "aeiouvéü"
	for i := 0; i < len(s); i++ {
		if strings.ContainsRune(vowels, rune(s[i])) {
			return s[:i], s[i:]
		}
	}
	return s, ""
}

// enRule: one latin letter-cluster -> viseme weights + inherent energy +
// relative duration.
type enRule struct {
	w      W6
	energy float64
	dur    float64
}

var enDigraphs = map[string]enRule{
	"igh": {zhBigOpen, 1.0, 1.0},
	"tch": {enPal, 0.5, 0.45},
	"dge": {enPal, 0.5, 0.45},
	"sch": {enSib, 0.5, 0.55},
	"sh":  {enPal, 0.5, 0.55},
	"ch":  {enPal, 0.5, 0.5},
	"th":  {enTip, 0.45, 0.5},
	"ph":  {enLabiod, 0.5, 0.55},
	"wh":  {enFullRnd, 0.7, 0.4},
	"ck":  {enVelar, 0.35, 0.25},
	"ng":  {enVelar, 0.6, 0.6},
	"qu":  {enVelar, 0.4, 0.45},
	"kn":  {enVelar, 0.35, 0.25},
	"wr":  {enRetro, 0.6, 0.5},
	"oo":  {enFullRnd, 1.0, 1.0},
	"ee":  {enSpread, 1.0, 1.0},
	"ea":  {enSpread, 1.0, 1.0},
	"ie":  {enSpread, 1.0, 0.9},
	"ei":  {enMidOpen, 1.0, 0.9},
	"ai":  {enMidOpen, 1.0, 0.9}, // EY = EH->IY glide
	"ay":  {enMidOpen, 1.0, 0.9},
	"ey":  {enMidOpen, 1.0, 0.9},
	"ou":  {enBigOpen, 1.0, 0.9}, // AW = AA->UW
	"ow":  {enHalfRnd, 1.0, 0.9}, // OW
	"oa":  {enHalfRnd, 1.0, 0.9},
	"oi":  {enHalfRnd, 1.0, 0.9}, // OY = AO->IY
	"oy":  {enHalfRnd, 1.0, 0.9},
	"au":  {enHalfRnd, 1.0, 0.9},
	"aw":  {enHalfRnd, 1.0, 0.9},
	"ew":  {enFullRnd, 1.0, 0.9},
	"ue":  {enFullRnd, 1.0, 0.9},
	"ui":  {enFullRnd, 1.0, 0.9},
}

var enSingles = map[rune]enRule{
	'a': {enBigOpen, 1.0, 0.9},
	'e': {enMidOpen, 1.0, 0.8},
	'i': {enSpread, 1.0, 0.8},
	'o': {enBigOpen, 1.0, 0.9},
	'u': {enShortRnd, 1.0, 0.7},
	'y': {enSpread, 0.7, 0.4},
	'b': {enBilab, 0.35, 0.25},
	'p': {enBilab, 0.35, 0.25},
	'm': {enBilab, 0.6, 0.55},
	'f': {enLabiod, 0.5, 0.5},
	'v': {enLabiod, 0.5, 0.55},
	'w': {enFullRnd, 0.7, 0.4},
	'l': {enTip, 0.7, 0.5},
	'r': {enRetro, 0.7, 0.5},
	'n': {enTip, 0.6, 0.55},
	't': {enTip, 0.35, 0.25},
	'd': {enTip, 0.35, 0.25},
	's': {enSib, 0.5, 0.55},
	'z': {enSib, 0.5, 0.55},
	'k': {enVelar, 0.35, 0.25},
	'g': {enVelar, 0.35, 0.25},
	'c': {enVelar, 0.35, 0.25},
	'j': {enPal, 0.5, 0.45},
	'x': {enVelar, 0.35, 0.3},
	'h': {zhRest, 0.3, 0.3}, // h弱化: energy modulation carries it (§3.3)
	'q': {enVelar, 0.35, 0.3},
}

// g2p converts text into raw segments with RELATIVE durations (weight
// stream, not yet placed on the clock). Punctuation becomes rests.
func g2p(text string) []rawSeg {
	var out []rawSeg
	hasCJK := false
	for _, r := range text {
		if isCJK(r) {
			hasCJK = true
			break
		}
	}
	if hasCJK {
		for _, r := range text {
			if isPunct(r) {
				out = append(out, rawSeg{w: zhRest, rest: true, dur: punctWeight(r)})
				continue
			}
			if isCJK(r) {
				py := pinyin.SinglePinyin(r, pinyinArgs)
				if len(py) == 0 {
					out = append(out, rawSeg{w: zhBigOpen, energy: 1, dur: 1})
					continue
				}
				s := strings.ToLower(py[0])
				initial, final := splitPinyin(s)
				prim, tail, two := zhFinalViseme(final)
				iniW, iniShare := zhInitialViseme(initial)
				finShare := 1.0 - iniShare
				if iniShare > 0 {
					out = append(out, rawSeg{w: iniW, energy: iniEnergy(iniW), dur: iniShare, bilab: iniW.Press >= 0.9})
				}
				if two {
					// diphthong: transition point at 60% of the final (§3.3)
					out = append(out, rawSeg{w: prim, energy: 1, dur: finShare * 0.6})
					out = append(out, rawSeg{w: tail, energy: 0.8, dur: finShare * 0.4})
				} else {
					out = append(out, rawSeg{w: prim, energy: 1, dur: finShare})
				}
				continue
			}
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				out = append(out, latinOne(r))
				continue
			}
			out = append(out, rawSeg{w: zhRest, rest: true, dur: 0.5})
		}
		return out
	}
	// pure latin: digraph-aware longest-match scan
	rs := []rune(strings.ToLower(text))
	for i := 0; i < len(rs); {
		r := rs[i]
		if isPunct(r) {
			out = append(out, rawSeg{w: zhRest, rest: true, dur: punctWeight(r)})
			i++
			continue
		}
		if unicode.IsDigit(r) || !unicode.IsLetter(r) {
			out = append(out, rawSeg{w: zhTip, energy: 0.6, dur: 0.6})
			i++
			continue
		}
		matched := false
		for n := 3; n >= 2 && !matched; n-- {
			if i+n <= len(rs) {
				sub := string(rs[i : i+n])
				if rule, ok := enDigraphs[sub]; ok {
					out = append(out, rawSeg{w: rule.w, energy: rule.energy, dur: rule.dur})
					i += n
					matched = true
				}
			}
		}
		if matched {
			continue
		}
		// word-final silent e after a consonant ("make", "time")
		if r == 'e' && i == len(rs)-1 && i > 0 && isConsonant(rs[i-1]) {
			i++
			continue
		}
		// doubled consonants read once ("better" -> one T beat)
		if i+1 < len(rs) && rs[i+1] == r && isConsonant(r) {
			if rule, ok := enSingles[r]; ok {
				out = append(out, rawSeg{w: rule.w, energy: rule.energy, dur: rule.dur})
				i += 2
				continue
			}
		}
		if rule, ok := enSingles[r]; ok {
			out = append(out, rawSeg{w: rule.w, energy: rule.energy, dur: rule.dur})
		}
		i++
	}
	return out
}

func isConsonant(r rune) bool {
	switch r {
	case 'b', 'c', 'd', 'f', 'g', 'h', 'j', 'k', 'l', 'm', 'n', 'p', 'q', 'r', 's', 't', 'v', 'w', 'x', 'y', 'z':
		return true
	}
	return false
}

func latinOne(r rune) rawSeg {
	if rule, ok := enSingles[unicode.ToLower(r)]; ok {
		return rawSeg{w: rule.w, energy: rule.energy, dur: rule.dur}
	}
	return rawSeg{w: zhTip, energy: 0.6, dur: 0.5}
}

func iniEnergy(w W6) float64 {
	if w.Press >= 0.9 {
		return 0.35 // stops: brief, near-silent closures
	}
	if w.Tongue > 0.3 || w.Teeth > 0.5 {
		return 0.5
	}
	return 0.7
}
