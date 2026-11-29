// export.go - the §3.7 timeline exporter: walks the 25fps weight stream
// and emits frame events with hysteresis, min-hold, jump limiting, fade
// durations and idle commands.
package lipsync

// Exporter tunables (spec §3.7).
const (
        Hysteresis   = 0.08 // 仅当"新帧距离 < 当前帧距离 - 0.08"才切换
        MinHoldMs    = 100  // 最短保持
        MinHoldBilab = 60   // 双唇闭合事件允许短至 60ms
        MaxDirectHop = 0.35 // 单步跳变限制（防 mush）：≤此值直接切 + 公式 fade
        FadeCapMs    = 100  // >0.35 且无中间帧链时 fade 封顶（短双重曝光无 mush）
        IdleGapMs    = 400  // 静音 >= 400ms -> cmd:idle
        IdleSettleMs = 100  // idle 后至少留 100ms 才值得插（防碎闪）
)

// pathPlan finds the frame chain from a to b over <= MaxDirectHop edges
// (BFS; returns intermediates EXCLUDING a and b). nil when no such chain
// exists - the canonical space's round cluster + kf05 island have no
// <=0.35 neighbors at all (the spec's own §4.2 table has this property;
// see the package doc deviation #3), so the caller falls back to a direct
// hop with fade capped at FadeCapMs.
func pathPlan(a, b *Frame) []*Frame {
        if a == b || a.ID == b.ID {
                return nil
        }
        type node struct {
                f    *Frame
                prev *node
        }
        visited := map[string]bool{a.ID: true}
        queue := []*node{{f: a}}
        var found *node
        for len(queue) > 0 && found == nil {
                cur := queue[0]
                queue = queue[1:]
                for i := range Canonical {
                        cand := &Canonical[i]
                        if visited[cand.ID] {
                                continue
                        }
                        if cur.f.W.dist(cand.W) > MaxDirectHop {
                                continue
                        }
                        nn := &node{f: cand, prev: cur}
                        visited[cand.ID] = true
                        if cand.ID == b.ID {
                                found = nn
                                break
                        }
                        queue = append(queue, nn)
                }
        }
        if found == nil {
                return nil
        }
        var chain []*Frame
        for n := found.prev; n != nil && n.f.ID != a.ID; n = n.prev {
                chain = append(chain, n.f)
        }
        for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
                chain[i], chain[j] = chain[j], chain[i]
        }
        return chain
}

// switchCandidate is one hysteresis-surviving switch point.
type switchCandidate struct {
        tick  int // index into the weight stream
        frame *Frame
}

// export walks the weight stream and produces the event list. The closing
// (mouth returning to rest after the last phoneme) needs no special-cased
// chain: the smoothed stream decays through the open ladder and the
// hysteresis walk emits those closes itself. Idle spans come from BOTH the
// real audio envelope (静音≥400ms per spec §3.7 - vendor gaps, punctuation
// beats) and from switch-candidate gaps (allocated rests - the belt to the
// envelope's suspenders, covering envelope read failures).
func export(frames []wframe, env *envelope) []tlEvent {
        if len(frames) < 2 {
                return nil
        }
        // 1) hysteresis + min-hold walk over nearest anchors
        var cands []switchCandidate
        cur := &Canonical[0] // starts closed
        lastSwitchTick := 0
        for i := 0; i < len(frames); i++ {
                w := frames[i].w
                nf := nearestFrame(w)
                nd := w.dist(nf.W)
                cd := w.dist(cur.W) // distance to the CURRENTLY SHOWN frame (fresh)
                if nf.ID == cur.ID {
                        _ = cd
                        continue
                }
                // hysteresis: switch only when the new frame is decisively closer
                // than the frame being shown (recomputed EVERY tick - a stale value
                // here once froze the mouth mid-sentence)
                if nd >= cd-Hysteresis {
                        continue
                }
                holdMs := MinHoldMs
                if cur.W.Press >= pressLock || nf.W.Press >= pressLock {
                        holdMs = MinHoldBilab
                }
                if (i-lastSwitchTick)*40 < holdMs && len(cands) > 0 {
                        continue
                }
                if d := cur.W.dist(nf.W); d > MaxDirectHop {
                        cands, cur = glide(cands, i, cur, nf)
                }
                cands = append(cands, switchCandidate{tick: i, frame: nf})
                lastSwitchTick = i
                cur = nf
        }

        // 2) events: t=0 closed seed, switches with fade, idle at >= 400ms gaps.
        // Chain events emitted back-to-back at the same stream tick space out to
        // >= MinHoldBilab each so every intermediate frame is actually SEEN.
        var evts []tlEvent
        evts = append(evts, tlEvent{TMs: 0, Frame: "kf01", FadeMs: 0, W: Canonical[0].W})
        prevFrame := &Canonical[0]
        for _, c := range cands {
                tMs := c.tick * 40
                if last := evts[len(evts)-1].TMs; tMs < last+MinHoldBilab {
                        tMs = last + MinHoldBilab // every frame (chain or stream) holds >= 60ms
                }
                // idle insertion (two channels, spec §3.7 静音≥400ms):
                //   a) envelope silence: the trailing ~400ms before the next switch
                //      was acoustically quiet (vendor gap / punctuation beats) -
                //      fires from gap >= 440ms;
                //   b) candidate gap: >= 600ms between switches (allocated rest -
                //      the belt to the envelope's suspenders, covering envelope read
                //      failures).
                // The idle command lands at last_event+400ms (the spec's threshold
                // moment) and always >= 40ms before the next switch.
                gap := tMs - evts[len(evts)-1].TMs
                if !isIdleCmd(evts[len(evts)-1]) && gap >= IdleGapMs+40 {
                        envSilent := envSilenceCovers(env, tMs)
                        if envSilent || gap >= IdleGapMs+2*IdleSettleMs {
                                evts = append(evts, tlEvent{TMs: evts[len(evts)-1].TMs + IdleGapMs, Cmd: "idle", FadeMs: 200})
                        }
                }
                d := prevFrame.W.dist(c.frame.W)
                fade := int(40 + 60*d)
                if d > MaxDirectHop && fade > FadeCapMs {
                        fade = FadeCapMs
                }
                evts = append(evts, tlEvent{TMs: tMs, Frame: c.frame.ID, FadeMs: fade, W: c.frame.W})
                prevFrame = c.frame
        }
        return evts
}

func isIdleCmd(e tlEvent) bool { return e.Cmd == "idle" }

// envSilenceCovers reports whether the AUDIO was quiet (envelope below
// idleEnvThr) for a full 400ms window ending ~100ms before tMs. The 100ms
// lead margin absorbs the coarticulation lookahead + smoothing lag: the
// MOUTH starts moving before the sound resumes, so the switch event lands
// up to ~100ms ahead of the acoustic onset.
const idleEnvThr = 0.06

func envSilenceCovers(env *envelope, tMs int) bool {
        if env == nil || len(env.rms) == 0 {
                return false
        }
        t1 := float64(tMs-100) / 1000
        if t1 <= 0 {
                return false
        }
        for t := t1 - IdleGapMs/1000.0; t <= t1-0.02; t += 0.02 {
                if env.envAt(t) >= idleEnvThr {
                        return false
                }
        }
        return true
}

// glide walks a big transition down the anchor ladder: BFS chain first
// (<= 0.35 edges where they exist), then RECURSIVE midpoint anchors for
// the island clusters (kf05 round / kf06 wide have no <= 0.35 neighbors
// in the spec's own §4.2 table) so the mouth walks the axis instead of
// teleporting. Returns the frame to continue from (the last inserted
// intermediate, or a unchanged when no useful step exists).
func glide(cands []switchCandidate, tick int, a, b *Frame) ([]switchCandidate, *Frame) {
        for _, mid := range pathPlan(a, b) {
                cands = append(cands, switchCandidate{tick: tick, frame: mid})
                a = mid
        }
        for depth := 0; depth < 3 && a.W.dist(b.W) > GlideTarget; depth++ {
                mid := nearestFrame(W6{
                        Open:   (a.W.Open + b.W.Open) / 2,
                        Round:  (a.W.Round + b.W.Round) / 2,
                        Wide:   (a.W.Wide + b.W.Wide) / 2,
                        Teeth:  (a.W.Teeth + b.W.Teeth) / 2,
                        Tongue: (a.W.Tongue + b.W.Tongue) / 2,
                        Press:  (a.W.Press + b.W.Press) / 2,
                })
                if mid.ID == a.ID || mid.ID == b.ID {
                        break // no useful midpoint (already the nearest to the midpoint)
                }
                cands = append(cands, switchCandidate{tick: tick, frame: mid})
                a = mid
        }
        return cands, a
}

// GlideTarget is the hop distance the recursive midpoint glide aims for
// (everything above MaxDirectHop tries to glide; 0.55 is the practical
// floor of the island clusters - below it the capped fade reads fine).
const GlideTarget = 0.55
