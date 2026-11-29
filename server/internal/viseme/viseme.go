// Package viseme builds mouth-shape timelines for the interviewer avatar
// (beta3.5 形象系统升级, docs 交互协议v3 §beta3.5).
//
// Design contract (owner-approved, from the "卡通对话产品标准形态" review):
//   - The TEXT is in our hands before TTS - no forced-alignment ML stack
//     (WhisperX + torch would break the single-binary deployment story and
//     macOS 10.15 support). Instead: text -> pinyin (go-pinyin, pure table
//     lookup, zero deps beyond it) -> viseme per syllable, then the whole
//     timeline is SCALED to the REAL audio duration parsed from the wav
//     header. Accuracy is ±50ms-class, which the client's 80ms shape lerp
//     smooths over - plenty for a cartoon face.
//   - Output contract (rides the TTS cache as a .vis.json sidecar, served at
//     /audio/tts/{key}.wav.vis): {"meta":{"dur":..,"lang":..,"source":..},
//     "visemes":[{"t":seconds,"v":"AA"},...]} - events at shape boundaries
//     only; the client holds each shape until the next event.
//   - Downgrade chain: no timeline -> client falls back to amplitude-driven
//     mouth -> static. The avatar is never dead.
package viseme

import (
        "encoding/binary"
        "encoding/json"
        "os"
        "strings"
        "unicode"

        "github.com/mozillazg/go-pinyin"
)

// Evt is one shape boundary: at t seconds the mouth becomes viseme v.
type Evt struct {
        T float64 `json:"t"`
        V string  `json:"v"`
}

// Meta describes the timeline provenance (client sanity checks + debugging).
// beta3.10: Onset/End carry the clip's AUDIBLE span (measured from the wav
// PCM); events are absolute seconds inside [Onset, End]. Ver=2 marks the
// onset-aware format - v1 sidecars (no Ver) are rebuilt on first read.
type Meta struct {
        Dur    float64 `json:"dur"`
        Lang   string  `json:"lang"`
        Source string  `json:"source"` // "pinyin" (zh) | "latin" (en heuristic)
        Onset  float64 `json:"onset,omitempty"`
        End    float64 `json:"end,omitempty"`
        Ver    int     `json:"ver,omitempty"`
}

// Timeline is the sidecar JSON document.
type Timeline struct {
        Meta    Meta  `json:"meta"`
        Visemes []Evt `json:"visemes"`
}

// pinyinArgs: normal (toneless) readings.
var pinyinArgs = pinyin.Args{Style: pinyin.Normal}

// isCJK reports whether r is a Han character (pinyin-able).
func isCJK(r rune) bool {
        return unicode.Is(unicode.Han, r)
}

// finalViseme maps a syllable's FINAL (韵母) to a mouth shape. The final's
// first vowel dominates the mouth; ai/ao-type two-vowel finals slide toward
// a settle shape (caller splits 70/30).
func finalViseme(final string) (string, string) {
        f := strings.ToLower(final)
        switch {
        case strings.HasPrefix(f, "a"):
                if len(f) > 1 && (f[1] == 'i' || f[1] == 'o' || f[1] == 'n') {
                        return "AA", "IH" // ai/ao/an/ang -> open then settle
                }
                return "AA", ""
        case strings.HasPrefix(f, "o"):
                return "OH", ""
        case strings.HasPrefix(f, "e"):
                return "EH", ""
        case strings.HasPrefix(f, "i"):
                return "IH", ""
        case strings.HasPrefix(f, "u"), strings.HasPrefix(f, "v"), strings.HasPrefix(f, "ü"):
                return "UW", ""
        case f == "":
                return "TD", "" // syllabic consonant fallback
        default:
                return "TD", ""
        }
}

// initialViseme maps a syllable's INITIAL (声母) to the shaping consonant:
// b/p/m close the lips first, f bites the lip - these carry most of the
// perceived "talking" quality. Strong stops (d/t/g/k) get a small TD beat.
func initialViseme(initial string) (string, float64) {
        switch strings.ToLower(initial) {
        case "b", "p", "m":
                return "MBP", 0.3
        case "f":
                return "FV", 0.3
        case "d", "t", "g", "k":
                return "TD", 0.18
        default:
                return "", 0
        }
}

// latinViseme maps one Latin rune to a mouth shape ("" = skip).
func latinViseme(r rune) string {
        switch unicode.ToLower(r) {
        case 'a':
                return "AA"
        case 'e':
                return "EH"
        case 'i', 'y':
                return "IH"
        case 'o':
                return "OH"
        case 'u', 'w':
                return "UW"
        case 'b', 'p', 'm':
                return "MBP"
        case 'f', 'v':
                return "FV"
        default:
                return "TD"
        }
}

// isPunct reports whether r reads as a REST gap.
func isPunct(r rune) bool {
        return strings.ContainsRune("，。！？；：、,.!?;:…—～\n\r\t", r) || unicode.IsSpace(r)
}

// punctWeight: sentence-final punctuation gets a real pause (the client also
// uses rest spans to raise a brow at the next sentence start).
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

// unit is one speech/rest candidate with a relative weight.
type unit struct {
        v      string
        isRest bool
        w      float64
}

// BuildTimeline converts text + the REAL audio duration into a viseme
// timeline. durSec <= 0 yields an empty timeline (client degrades to the
// amplitude-driven mouth). Legacy entry point: the audible span is the whole
// clip; beta3.10 callers pass the measured span via BuildTimelineIn.
func BuildTimeline(text string, durSec float64) Timeline {
        return BuildTimelineIn(text, durSec, 0, durSec)
}

// BuildTimelineIn is the beta3.10 onset-aware timeline builder. onset/end
// delimit the AUDIBLE span (from WavAudibleSpan); events are laid out inside
// [onset+lead, end-tail] so the mouth starts when sound is actually heard,
// not at file t=0 (fade-ins, vendor leading beeps, TTS leading
// silence), and rests only after the last audible sample (fade-outs). A span
// that degenerates (<0.2s) yields an empty timeline - the client then falls
// back to amplitude mode, which is inherently aligned.
func BuildTimelineIn(text string, durSec, onset, end float64) Timeline {
        if durSec <= 0 || strings.TrimSpace(text) == "" {
                return Timeline{}
        }
        if onset < 0 || end <= onset || end > durSec {
                onset, end = 0, durSec
        }
        if end-onset < 0.2 {
                return Timeline{}
        }
        span := end - onset
        lang := "zh"
        hasCJK := false
        for _, r := range text {
                if isCJK(r) {
                        hasCJK = true
                        break
                }
        }
        if !hasCJK {
                lang = "en"
        }

        var units []unit
        for _, r := range text {
                if isPunct(r) {
                        units = append(units, unit{v: "rest", isRest: true, w: punctWeight(r)})
                        continue
                }
                if isCJK(r) {
                        py := pinyin.SinglePinyin(r, pinyinArgs)
                        if len(py) == 0 {
                                units = append(units, unit{v: "AA", w: 1})
                                continue
                        }
                        s := strings.ToLower(py[0])
                        initial, final := splitPinyin(s)
                        prim, tail := finalViseme(final)
                        if tail != "" {
                                units = append(units, unit{v: prim, w: 0.7}, unit{v: tail, w: 0.3})
                        } else {
                                units = append(units, unit{v: prim, w: 1})
                        }
                        if iv, iw := initialViseme(initial); iv != "" && iw > 0 {
                                // consonant shapes the mouth BEFORE the vowel: splice it in
                                idx := len(units) - 1 // before the primary (or its tail)
                                units = append(units, unit{})
                                copy(units[idx+1:], units[idx:])
                                units[idx] = unit{v: iv, w: iw}
                        }
                        continue
                }
                if unicode.IsLetter(r) || unicode.IsDigit(r) {
                        if v := latinViseme(r); v != "" {
                                units = append(units, unit{v: v, w: 0.55})
                        }
                        continue
                }
                units = append(units, unit{v: "TD", w: 0.5})
        }
        if len(units) == 0 {
                return Timeline{}
        }

        // time budget (all relative to the audible span): lead rest 60ms,
        // tail 30ms; speech and rest pools share the usable span (rests
        // capped at 45% so punctuation-heavy text still reads as talking,
        // not Morse code). beta3.10: lead sits AFTER the measured onset, and
        // the closing rest lands just past the measured end - the mouth
        // starts with the first audible sample and stops only after the
        // last one (old code padded 100ms of tail inside the clip, which
        // read as "mouth stops while the voice fades out").
        lead, tailRest := 0.06, 0.03
        usable := span - lead - tailRest
        if usable <= 0.2 {
                return Timeline{}
        }
        var speechW, restW float64
        for _, u := range units {
                if u.isRest {
                        restW += u.w
                } else {
                        speechW += u.w
                }
        }
        var evts []Evt
        t := onset + lead
        limit := onset + span - tailRest
        push := func(v string, at float64) {
                if at >= limit {
                        return
                }
                if n := len(evts); n > 0 && evts[n-1].V == v {
                        return // merge consecutive duplicates
                }
                evts = append(evts, Evt{T: round3(at), V: v})
        }
        push("rest", 0)
        switch {
        case speechW > 0 && restW > 0:
                restTime := usable * (restW / (speechW + restW))
                if restTime > usable*0.45 {
                        restTime = usable * 0.45
                }
                speechTime := usable - restTime
                for _, u := range units {
                        dur := 0.0
                        if u.isRest {
                                dur = restTime * (u.w / restW)
                        } else {
                                dur = speechTime * (u.w / speechW)
                        }
                        push(u.v, t)
                        t += dur
                }
        case speechW > 0:
                for _, u := range units {
                        dur := usable * (u.w / speechW)
                        push(u.v, t)
                        t += dur
                }
        default: // pure punctuation - degenerate, keep the client on energy mode
                return Timeline{}
        }
        if len(evts) < 2 {
                return Timeline{}
        }
        evts = append(evts, Evt{T: round3(min(end+0.02, durSec)), V: "rest"})
        return Timeline{
                Meta:    Meta{Dur: round3(durSec), Lang: lang, Source: "pinyin_or_latin", Onset: round3(onset), End: round3(end), Ver: 2},
                Visemes: evts,
        }
}

// splitPinyin splits one toneless pinyin syllable into initial + final
// (zh/ch/sh are two-letter initials; the first vowel starts the final).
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

// WavDuration parses a RIFF/WAVE header and returns the clip duration in
// seconds. Handles both the canonical 44-byte layout and chunked variants
// (extra chunks before "data"): walk chunk ids until "data" is found.
func WavDuration(path string) (float64, error) {
        b, err := os.ReadFile(path)
        if err != nil {
                return 0, err
        }
        if len(b) < 44 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
                return 0, os.ErrInvalid
        }
        byteRate := uint32(b[28]) | uint32(b[29])<<8 | uint32(b[30])<<16 | uint32(b[31])<<24
        if byteRate == 0 {
                return 0, os.ErrInvalid
        }
        off := 12
        for off+8 <= len(b) {
                id := string(b[off : off+4])
                sz := uint32(b[off+4]) | uint32(b[off+5])<<8 | uint32(b[off+6])<<16 | uint32(b[off+7])<<24
                if id == "data" {
                        return float64(sz) / float64(byteRate), nil
                }
                off += 8 + int(sz)
                if sz%2 == 1 {
                        off++ // chunks are word-aligned
                }
        }
        return 0, os.ErrInvalid
}

// WavAudibleSpan measures when a clip is actually AUDIBLE and returns
// (onset, end, dur) in seconds (beta3.10). The old timeline builder stretched
// text over the raw file duration, so fade-ins (offline tone), vendor
// leading watermarks and TTS leading silence made the mouth move before any
// sound, and trailing fades made it stop before the voice ended.
//
// Method: 20ms peak windows over the PCM; a window is active when its peak
// clears max(2.8% full-scale, 5% of the clip peak). Leading "beep-class"
// bursts - an active run shorter than 150ms followed by a >=150ms gap, e.g.
// vendor watermark chirps - are skipped, so onset lands on the first
// SUSTAINED voiced run (real speech words survive: even a clipped "好。"
// sustains >150ms). end = last active window + 50ms release margin (clamped).
// Non-16-bit / unparsable input returns an error; callers fail open to
// (0, dur).
func WavAudibleSpan(path string) (onset, end, dur float64, err error) {
        b, err := os.ReadFile(path)
        if err != nil {
                return 0, 0, 0, err
        }
        if len(b) < 44 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
                return 0, 0, 0, os.ErrInvalid
        }
        // walk chunks: capture fmt + data span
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
                return 0, 0, 0, os.ErrInvalid
        }
        frames := len(data) / (2 * channels)
        dur = float64(frames) / float64(sampleRate)
        if dur <= 0 {
                return 0, 0, 0, os.ErrInvalid
        }
        // 20ms peak windows
        win := sampleRate / 50
        if win < 1 {
                win = 1
        }
        nWin := (frames + win - 1) / win
        peaks := make([]float64, nWin)
        for i := 0; i < nWin; i++ {
                start := i * win
                stop := start + win
                if stop > frames {
                        stop = frames
                }
                pk := 0
                for f := start; f < stop; f++ {
                        for c := 0; c < channels; c++ {
                                s := int16(binary.LittleEndian.Uint16(data[(f*channels+c)*2:]))
                                a := int(s)
                                if a < 0 {
                                        a = -a
                                }
                                if a > pk {
                                        pk = a
                                }
                        }
                }
                peaks[i] = float64(pk)
        }
        var clipPeak float64
        for _, p := range peaks {
                if p > clipPeak {
                        clipPeak = p
                }
        }
        thr := 900.0 // ~2.8% FS absolute floor
        if r := clipPeak * 0.05; r > thr {
                thr = r
        }
        if clipPeak <= thr {
                return 0, 0, dur, os.ErrInvalid // essentially silent clip
        }
        active := make([]bool, nWin)
        first, last := -1, -1
        for i, p := range peaks {
                active[i] = p >= thr
                if active[i] {
                        if first < 0 {
                                first = i
                        }
                        last = i
                }
        }
        if first < 0 {
                return 0, 0, dur, os.ErrInvalid
        }
        // skip leading beep-class bursts: short active runs (<150ms) that
        // are followed by a real gap (>=150ms) - the first run lasting
        // >=150ms is the speech onset run.
        winSec := float64(win) / float64(sampleRate)
        start := first
        for {
                runEnd := start
                for runEnd+1 < nWin && active[runEnd+1] {
                        runEnd++
                }
                runMs := float64(runEnd-start+1) * winSec * 1000
                if runMs >= 150 {
                        break // sustained run = speech
                }
                // gap after this short run
                gapStart := runEnd + 1
                gapEnd := gapStart
                for gapEnd < nWin && !active[gapEnd] {
                        gapEnd++
                }
                gapMs := float64(gapEnd-gapStart) * winSec * 1000
                if gapEnd >= nWin || gapMs < 150 {
                        break // no clear gap after: keep this run as onset
                }
                start = gapEnd // skip the beep-class burst + its gap
        }
        onset = float64(start*win)/float64(sampleRate) - 0.03
        if onset < 0 {
                onset = 0
        }
        end = float64((last+1)*win)/float64(sampleRate) + 0.05
        if end > dur {
                end = dur
        }
        if end <= onset {
                onset, end = 0, dur
        }
        return onset, end, dur, nil
}

// WriteSidecar renders the timeline JSON to path (no-op on empty timeline:
// absence = client degrades gracefully).
func WriteSidecar(path string, tl Timeline) error {
        if len(tl.Visemes) == 0 {
                return nil
        }
        b, err := json.Marshal(tl)
        if err != nil {
                return err
        }
        return os.WriteFile(path, b, 0o644)
}

// ReadSidecar loads a previously written timeline (nil when absent/invalid).
func ReadSidecar(path string) *Timeline {
        b, err := os.ReadFile(path)
        if err != nil {
                return nil
        }
        var tl Timeline
        if json.Unmarshal(b, &tl) != nil || len(tl.Visemes) == 0 || tl.Meta.Dur <= 0 {
                return nil
        }
        return &tl
}

func round3(v float64) float64 {
        return float64(int(v*1000+0.5)) / 1000
}
