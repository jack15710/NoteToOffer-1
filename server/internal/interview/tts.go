// tts.go — TTS 三件套：{key}.wav + {key}.wav.vis（音素→口型事件）+ {key}.wav.tl（25fps 6轴权重时间轴）。
//
// 供应商（v3.9.13 无 mock 纪律版）：仅云端真实合成（工作流 iv_tts 节点绑定）或端侧
// （client_side 条目 → App 本地合成，服务端不下发音频）。缓存键 = sha256(text+voice+prosody)，
// 跨用户命中即零成本（契约 F6 成本阀门；缓存键不含用户身份）。
// 未绑定云端且非端侧 → 硬报错（题目文本照常下发，音频轨省略——绝不伪造合成音）。
package interview

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/lipsync"
	tts "pivotpath/server/internal/tts"
	"pivotpath/server/internal/viseme"
)

// TTS 三件套产物
type TTSOut struct {
	Key     string
	WavPath string
	DurSec  float64
}

// ttsCacheKey 缓存键：文本+音色+韵律（人格）——同文本不同人格不同产物（增量 I §3.4）
func ttsCacheKey(text, voice string, rate float64) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%g", text, voice, rate)))
	return hex.EncodeToString(h[:16])
}

// synthesizeTTS 合成（或命中缓存）并生成三件套。
// v3.9.13 三轨（工作流 iv_tts 节点解析，绑定即用户意图）：
//   - 端侧条目（client_side）→ 返回 (nil, nil)：不下发音频，客户端 App 本地合成（零云成本）；
//   - 云端条目 → 按条目供应商直调（SynthesizeVia）；未配置接入点/密钥由网关硬报错；
//   - 未绑定且无全局云端供应商 → 硬报错（turnView 省略 audio 键，题目文本照常——不伪造合成音）。
//
// 失败返回 error → turnView 省略 audio 键（不黑洞）。sid 用于每场成本归因（云轨成本计入本场）。
func (s *Service) synthesizeTTS(sid, text, voice string, rate float64) (*TTSOut, error) {
	cfg := s.Cfg.Server().Interview.TTS
	if voice == "" {
		voice = cfg.Voice
	}
	ttsTrack, ttsSupplier, _, _ := s.Cfg.VoiceTracks("")
	if ttsTrack == "client" {
		return nil, nil // v3.9 端侧轨：App 本地合成——服务端不出这块钱（口型由客户端驱动）
	}
	key := ttsCacheKey(text, voice, rate)
	dir := filepath.Join(s.DataDir, "tts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	wavPath := filepath.Join(dir, key+".wav")

	if _, err := os.Stat(wavPath); err != nil {
		// 未命中缓存：云供应商直调（工作流绑定条目优先于全局 tts.supplier；未配置 → 硬报错）
		var ttsEntry *config.ModelEntry
		if e, ok := s.Cfg.ResolveNodeModel("iv_tts"); ok {
			ttsEntry = &e
		}
		resp, serr := s.TTS.SynthesizeVia(context.Background(), ttsSupplier, ttsEntry, tts.SynthReq{
			Text: text, Voice: voice, Rate: rate, Stage: "question",
			BizType: "interview", BizID: sid,
		})
		if serr != nil {
			return nil, serr
		}
		if err := os.WriteFile(wavPath, resp.Audio, 0o644); err != nil {
			return nil, err
		}
	} else if s.TTS != nil {
		// 三件套命中（跨用户/跨场次零成本；F6 缓存阀门）——记一笔零成本出声
		s.TTS.LogServe(tts.SynthReq{Text: text, Voice: voice, Rate: rate, Stage: "question", BizType: "interview", BizID: sid}, true)
	}

	// 三件套 sidecar：即便 wav 命中缓存也幂等重算（timeline 重建零成本，规格原文）
	onset, end, dur, err := viseme.WavAudibleSpan(wavPath)
	if err != nil {
		onset, end, dur = 0, 0, wavDurationFallback(wavPath)
	}
	visPath := wavPath + ".vis"
	_ = viseme.WriteSidecar(visPath, viseme.BuildTimelineIn(text, dur, onset, end))
	tlPath := wavPath + ".tl"
	_ = lipsync.WriteSidecar(tlPath, lipsync.BuildTimeline(text, dur, onset, end, wavPath))
	return &TTSOut{Key: key, WavPath: wavPath, DurSec: dur}, nil
}

// ttsFiles 按缓存键解析三件套路径（HTTP 服务用）
func (s *Service) ttsFiles(key string) (wav, vis, tl string) {
	p := filepath.Join(s.DataDir, "tts", key+".wav")
	return p, p + ".vis", p + ".tl"
}

func wavDurationFallback(path string) float64 {
	b, err := os.ReadFile(path)
	if err != nil || len(b) < 44 {
		return 0
	}
	byteRate := uint32(b[28]) | uint32(b[29])<<8 | uint32(b[30])<<16 | uint32(b[31])<<24
	if byteRate == 0 {
		return 0
	}
	sz := uint32(b[40]) | uint32(b[41])<<8 | uint32(b[42])<<16 | uint32(b[43])<<24
	return float64(sz) / float64(byteRate)
}

// ConfigTTS 暴露给路由层的 TTS 配置
func (s *Service) ConfigTTS() config.TTSCfg { return s.Cfg.Server().Interview.TTS }

// TTSPaths 按缓存键解析三件套路径（HTTP 服务层用）
func (s *Service) TTSPaths(key string) (wav, vis, tl string) {
	return s.ttsFiles(key)
}
