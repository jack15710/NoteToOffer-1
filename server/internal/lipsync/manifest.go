// manifest.go - the canonical asset-pack frame space (spec §2.3 + §4.2).
//
// The exporter plans frame paths against THIS anchor table (embedded; it is
// the spec's 15-frame anchor table verbatim, "tex" read as 0.5-0.6 on the
// teeth/tongue axes). Asset packs (client-side manifests) declare which
// subset they implement plus their own anchors; clients remap canonical ids
// to their nearest own anchor. Densifying a pack 15 -> 30 frames changes
// nothing here (spec §3.7.6 / ADR-06).
package lipsync

// Frame is one canonical keyframe anchor.
type Frame struct {
        ID string `json:"id"`
        W  W6     `json:"weights"`
}

// Canonical is the 15-frame anchor table from spec §4.2. "tex" reads as
// teeth 0.3 / tongue 0.2 (the visibility levels the vowel targets carry -
// this keeps the 大开 target -> kf04 round-trip tight in Test A and the
// open-chain hops <= 0.25). kf07/kf08 are the idle micro-tilt frames (same
// closed weights; whole-image tilt is the pack's art, not a weight-space
// property).
var Canonical = []Frame{
        {"kf01", W6{}},                                                           // 闭嘴微笑
        {"kf02", W6{Open: 0.20, Teeth: 0.3, Tongue: 0.2}},                       // warp sy=0.34
        {"kf03", W6{Open: 0.50, Teeth: 0.3, Tongue: 0.2}},                       // warp sy=0.62
        {"kf04", W6{Open: 1.0, Teeth: 0.3, Tongue: 0.2}},                        // warp sx=1.03 sy=1.06
        {"kf05", W6{Open: 0.35, Round: 1.0, Tongue: 0.8}},                       // 圆孔+舌面
        {"kf06", W6{Open: 0.15, Wide: 1.0, Teeth: 0.4}},                         // 扁透镜
        {"kf07", W6{}},                                                          // idle tilt -0.7°
        {"kf08", W6{}},                                                          // idle tilt +0.7°
        {"kf09", W6{Open: 0.10, Press: 0.2}},                                    // warp sy=0.20
        {"kf10", W6{Open: 0.35}},                                                // warp sy=0.48
        {"kf11", W6{Open: 0.75, Teeth: 0.3, Tongue: 0.2}},                       // warp sx=1.015 sy=0.84
        {"kf12", W6{Open: 0.5, Round: 0.5, Teeth: 0.5, Tongue: 0.2}},            // 窄椭圆+牙面带
        {"kf13", W6{Open: 0.2, Round: 0.35}},                                    // 扁圆
        {"kf14", W6{Open: 0.3, Round: 0.7, Tongue: 0.4}},                        // 中圆+弱舌面
        {"kf15", W6{Open: 0.10, Wide: 0.5}},                                     // 半长扁缝
}

// nearestFrame returns the canonical anchor closest to w in 6D.
func nearestFrame(w W6) *Frame {
        best := &Canonical[0]
        bd := w.dist(Canonical[0].W)
        for i := 1; i < len(Canonical); i++ {
                if d := w.dist(Canonical[i].W); d < bd {
                        bd = d
                        best = &Canonical[i]
                }
        }
        return best
}

// frameByID finds a canonical anchor by id (nil if unknown).
func frameByID(id string) *Frame {
        for i := range Canonical {
                if Canonical[i].ID == id {
                        return &Canonical[i]
                }
        }
        return nil
}

// IdleLoop is the idle suggestion carried in every timeline (spec §2.2).
// 7-frame packs remap kf07/kf08 onto their closed base (the loop collapses
// to a held closed frame - exactly the beta3.9 idle behavior; the canvas
// engine's breath/hair-sway micro-morphs keep running on top).
var IdleLoop = []string{"kf01", "kf07", "kf01", "kf08"}

const IdleStepMs = 900
