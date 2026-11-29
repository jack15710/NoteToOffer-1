// engine.go - the §3.4/§3.5/§3.6 weight-stream engine: turns placed
// phoneme segments into a 25fps 6-axis weight stream, then lets the
// exporter (export.go) walk it into frame events.
package lipsync

import "math"

// Tunables (spec ranges; the picked values sit mid-range).
const (
        fps        = 25
        dtSec      = 0.04 // 1/fps
        tauOpenMs  = 55   // §3.5: 张口方向 50~60ms
        tauCloseMs = 32   // §3.5: 闭合方向 25~40ms (closing MUST be faster)
        snapOpen   = 0.08 // §3.5: 双唇音吸附 |open| < 0.08 -> 0

        winMs     = 135 // §3.4: 协同发音窗口 120~150ms
        lookMs    = 100 // §3.4: lookahead 80~120ms (round/wide pre-ramp)
        pressLock = 0.9 // §3.4: 闭唇锁定 press >= 0.9
)

// phn is one phoneme segment placed on the clip clock (seconds).
type phn struct {
        t0, t1 float64
        w      W6
        energy float64
        rest   bool
        bilab  bool
}

// placeSegs scales the raw G2P stream onto the audible span [onset,end]:
// speech and rest pools share the span (rests capped at 45% so heavily
// punctuated text still reads as talking, not Morse code - beta3.5 rule
// kept, it was owner-validated). A 60ms lead rest opens the clip, a 30ms
// tail rest closes it.
func placeSegs(raw []rawSeg, onset, end float64) []phn {
        if len(raw) == 0 || end-onset < 0.2 {
                return nil
        }
        var speechW, restW float64
        for _, s := range raw {
                if s.rest {
                        restW += s.dur
                } else {
                        speechW += s.dur
                }
        }
        if speechW <= 0 {
                return nil
        }
        span := end - onset
        lead, tail := 0.06, 0.03
        usable := span - lead - tail
        if usable <= 0.1 {
                return nil
        }
        restTime := 0.0
        if restW > 0 {
                restTime = usable * (restW / (speechW + restW))
                if restTime > usable*0.45 {
                        restTime = usable * 0.45
                }
        }
        speechTime := usable - restTime

        out := make([]phn, 0, len(raw)+2)
        t := onset + lead
        out = append(out, phn{t0: onset, t1: t, w: zhRest, rest: true})
        for _, s := range raw {
                d := 0.0
                if s.rest {
                        if restW > 0 {
                                d = restTime * (s.dur / restW)
                        }
                } else {
                        d = speechTime * (s.dur / speechW)
                }
                if d <= 0 {
                        continue
                }
                out = append(out, phn{t0: t, t1: t + d, w: s.w, energy: s.energy, rest: s.rest, bilab: s.bilab})
                t += d
        }
        out = append(out, phn{t0: t, t1: end + 0.02, w: zhRest, rest: true})
        return out
}

// targetAt computes the coarticulated target at time t (§3.4):
//   - base window: [t-35ms, t+100ms], triangular weight (peak at t+32ms)
//     weighted by each phoneme's inherent energy;
//   - round/wide axes additionally see phonemes up to lookMs AHEAD of their
//     onset with a linear pre-ramp (预期性协同发音: lips round BEFORE the
//     o/u arrives);
//   - a bilabial (press >= 0.9) LOCKS the whole vector to full closure
//     during its own span (the window must not blur m shut).
func targetAt(phns []phn, t float64) W6 {
        // bilabial lock first
        for i := range phns {
                if phns[i].bilab && t >= phns[i].t0 && t < phns[i].t1 {
                        return zhBilab
                }
        }
        var acc W6
        var wsum float64
        base := winMs / 1000.0
        back, fwd := base*0.26, base*0.74 // 35ms back / 100ms fwd
        for i := range phns {
                p := &phns[i]
                if p.rest || p.t1 <= t-back || p.t0 > t+fwd {
                        continue
                }
                // overlap of the phoneme with the window
                lo := p.t0
                if lo < t-back {
                        lo = t-back
                }
                hi := p.t1
                if hi > t+fwd {
                        hi = t+fwd
                }
                if hi <= lo {
                        continue
                }
                // triangular weight: peak where the phoneme covers the window center
                c := (lo + hi) / 2
                peak := t + fwd*0.32 // window energy center
                d := math.Abs(c - peak)
                tri := 1 - d/(fwd+back)
                if tri < 0 {
                        tri = 0
                }
                k := tri * p.energy * (hi - lo)
                if k <= 0 {
                        continue
                }
                acc.Open += p.w.Open * k
                acc.Round += p.w.Round * k
                acc.Wide += p.w.Wide * k
                acc.Teeth += p.w.Teeth * k
                acc.Tongue += p.w.Tongue * k
                acc.Press += p.w.Press * k
                wsum += k
        }
        // lookahead: next phoneme's round/wide pre-ramps 100ms before onset
        for i := range phns {
                p := &phns[i]
                if p.rest || p.bilab {
                        continue
                }
                if p.w.Round < 0.3 && p.w.Wide < 0.5 {
                        continue // only shape-y phonemes pre-cue
                }
                pre := lookMs / 1000.0
                if p.t0 > t && p.t0 <= t+pre && wsum > 0 {
                        ramp := 1 - (p.t0-t)/pre // 0 -> 1 as the phoneme approaches
                        acc.Round += p.w.Round * ramp * 0.35 * wsum
                        acc.Wide += p.w.Wide * ramp * 0.35 * wsum
                        // renormalize-ish: the extra cue is small by design
                }
        }
        if wsum <= 0 {
                return zhRest
        }
        return W6{
                Open:   acc.Open / wsum,
                Round:  clamp01(acc.Round / wsum),
                Wide:   clamp01(acc.Wide / wsum),
                Teeth:  clamp01(acc.Teeth / wsum),
                Tongue: clamp01(acc.Tongue / wsum),
                Press:  clamp01(acc.Press / wsum),
        }
}

// smooth runs the §3.5 asymmetric first-order exponential smoother over the
// 25fps target stream. w += (target - w) * k,  k = 1 - e^(-dt/tau).
// The open axis gets the asymmetric tau (opening slower than closing);
// the other axes use the opening tau (no asymmetry is specified for them).
// |open| < 0.08 snaps to 0 (双唇音吸附 - kills "never quite closed").
func smooth(target func(t float64) W6, tStart, tEnd float64) []wframe {
        n := int((tEnd-tStart)/dtSec) + 1
        if n < 2 {
                return nil
        }
        out := make([]wframe, 0, n)
        var w = W6{} // starts closed
        kOpen := 1 - math.Exp(-dtSec/(tauOpenMs/1000.0))
        kClose := 1 - math.Exp(-dtSec/(tauCloseMs/1000.0))
        kRest := 1 - math.Exp(-dtSec/(tauOpenMs/1000.0))
        for i := 0; i < n; i++ {
                t := tStart + float64(i)*dtSec
                tg := target(t)
                ko := kOpen
                if tg.Open < w.Open {
                        ko = kClose
                }
                w.Open += (tg.Open - w.Open) * ko
                w.Round += (tg.Round - w.Round) * kRest
                w.Wide += (tg.Wide - w.Wide) * kRest
                w.Teeth += (tg.Teeth - w.Teeth) * kRest
                w.Tongue += (tg.Tongue - w.Tongue) * kRest
                w.Press += (tg.Press - w.Press) * kRest
                if w.Open < snapOpen && tg.Open < snapOpen {
                        w.Open = 0
                }
                if w.Press > pressLock {
                        w.Open = 0 // closure dominates
                }
                out = append(out, wframe{t: t, w: w})
        }
        return out
}

// wframe is one 25fps weight sample.
type wframe struct {
        t float64
        w W6
}

// envelope is the §3.6 RMS loudness curve: 20ms windows over the PCM,
// normalized by the 95th percentile of ACTIVE windows. Values past p95
// clamp to 1 (the spec's "95 分位归一化").
type envelope struct {
        sr    int
        win   int     // samples per 20ms window
        rms   []float64
        p95   float64
        t0, t1 float64 // the audible span the envelope covers
}

// envAt returns the normalized envelope at time t (0 outside coverage).
func (e *envelope) envAt(t float64) float64 {
        if e == nil || len(e.rms) == 0 {
                return 0
        }
        idx := int((t - e.t0) / 0.02)
        if idx < 0 || idx >= len(e.rms) || e.p95 <= 0 {
                return 0
        }
        v := e.rms[idx] / e.p95
        if v > 1 {
                v = 1
        }
        return v
}

// modulate applies §3.6: open_final = open * (0.55 + 0.45 * env). Light
// syllables drop toward half-open automatically; the envelope is ALSO the
// degrade mode's driver (no timeline -> client amplitude path).
func modulate(frames []wframe, env *envelope) {
        if env == nil || len(env.rms) == 0 {
                return
        }
        for i := range frames {
                g := 0.55 + 0.45*env.envAt(frames[i].t)
                frames[i].w.Open *= g
                if frames[i].w.Open > 1 {
                        frames[i].w.Open = 1
                }
        }
}

func clamp01(v float64) float64 {
        if v < 0 {
                return 0
        }
        if v > 1 {
                return 1
        }
        return v
}

func sqrt(v float64) float64 { return math.Sqrt(v) }
