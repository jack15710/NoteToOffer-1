// mock.go — mock TTS：确定性音调 WAV（coldstart speech.MockProvider.TTS 同源——
// 每字一语音槽+标点真静音；与 interview.mockTonePCM 等价，走查基线不变）。
package tts

import (
	"encoding/binary"
	"math"
)

func synthMock(text string, rate float64) ([]byte, string, error) {
	pcm, sr := mockTonePCM(text, 12, rate)
	wav, err := pcmToWav(pcm, sr)
	if err != nil {
		return nil, "", err
	}
	return wav, "audio/wav", nil
}

// mockTonePCM 每字一等分语音槽（起音-保持-释放-静默垫），标点槽真静音
func mockTonePCM(text string, maxSec int, rate float64) ([]int16, int) {
	dur := float64(len([]rune(text))) * 0.05
	if rate > 0 && rate != 1 {
		dur /= rate
	}
	if dur > float64(maxSec) {
		dur = float64(maxSec)
	}
	if dur < 1 {
		dur = 1
	}
	sr := 8000
	n := int(dur * float64(sr))
	runes := []rune(text)
	slots := len(runes)
	if slots < 1 {
		slots = 1
	}
	slotDur := dur / float64(slots)
	punct := make([]bool, slots)
	for i, r := range runes {
		switch r {
		case '，', '。', '！', '？', '；', '：', '、', ',', '.', '!', '?', ';', ':', '…', '—', '~', '～', '\n', ' ':
			punct[i] = true
		}
	}
	pad := 0.04 / slotDur
	if pad < 0.2 {
		pad = 0.2
	}
	if pad > 0.5 {
		pad = 0.5
	}
	voiced := 1 - pad
	atk := 0.008 / slotDur
	if atk > 0.15*voiced {
		atk = 0.15 * voiced
	}
	rel := 0.3
	pcm := make([]int16, n)
	for i := 0; i < n; i++ {
		t := float64(i) / float64(sr)
		idx := int(t / slotDur)
		if idx >= slots {
			idx = slots - 1
		}
		ph := (t - float64(idx)*slotDur) / slotDur
		var env float64
		switch {
		case ph >= voiced:
			env = 0
		case ph < atk:
			env = ph / atk
		case ph > voiced*(1-rel):
			env = (voiced - ph) / (voiced * rel)
		default:
			env = 1
		}
		if env < 0 {
			env = 0
		}
		if punct[idx] {
			env = 0
		}
		f := 220.0 + 55.0*float64(idx%3)
		pcm[i] = int16(6000 * env * math.Sin(2*math.Pi*f*t))
	}
	return pcm, sr
}

// pcmToWav PCM16 → WAV 容器
func pcmToWav(pcm []int16, sr int) ([]byte, error) {
	n := len(pcm) * 2
	out := make([]byte, 44+n)
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(36+n))
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:], 16)
	binary.LittleEndian.PutUint16(out[20:], 1)
	binary.LittleEndian.PutUint16(out[22:], 1)
	binary.LittleEndian.PutUint32(out[24:], uint32(sr))
	binary.LittleEndian.PutUint32(out[28:], uint32(sr*2))
	binary.LittleEndian.PutUint16(out[32:], 2)
	binary.LittleEndian.PutUint16(out[34:], 16)
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:], uint32(n))
	for i, v := range pcm {
		binary.LittleEndian.PutUint16(out[44+i*2:], uint16(v))
	}
	return out, nil
}
