// Package tts 云语音合成供应商网关（v3.5：字节火山 / 阿里百炼 / Azure / mock）。
//
// 需求口径：日常面试 TTS 全部端侧（AVSpeechSynthesizer，零成本）；
// 云 TTS 只在高品质冲刺包（单次收费、后台处理）与后台试听场景启用——
// 供应商由 server.json tts.supplier 热切换，产物统一 16k mono PCM WAV（口型三件套管线要求）。
//
// 纪律：每次调用落 tts_calls 账本（含 cached 标记与成本估算）；失败由调用方降级
// （mock 音调兜底或纯文本出题——面试间永不因 TTS 黑洞，纪要 v2 伴生 bug 修复）。
package tts

import (
        "context"
        "database/sql"
        "fmt"
        "log"
        "os"
        "time"

        "pivotpath/server/internal/config"
)

// SynthReq 合成请求
type SynthReq struct {
        Text    string
        Voice   string  // 空取供应商默认
        Rate    float64 // 语速倍率（人格注入）
        Stage   string  // sprint | question | admin_test
        Account string
        BizType string // v3.5.1 业务归因（interview 等；每场成本核算）
        BizID   string // 面试 sid 等
}

// SynthResp 合成结果 + 计量
type SynthResp struct {
        Audio     []byte
        Mime      string // audio/wav（管线统一）
        LatencyMs int64
        CostYuan  float64
}

// Service TTS 网关
type Service struct {
        DB  *sql.DB
        Cfg *config.Manager
        // VersionStamp 当前生效配置版本 id（cfgver 注入；账本按版本核算用）
        VersionStamp func() int64
}

func (s *Service) stamp() int64 {
        if s.VersionStamp != nil {
                return s.VersionStamp()
        }
        return 0
}

// New 构造
func New(db *sql.DB, cfg *config.Manager) *Service { return &Service{DB: db, Cfg: cfg} }

// Supplier 当前供应商
func (s *Service) Supplier() string { return s.Cfg.Server().TTS.Supplier }

// SynthesizeVia v3.9：按工作流节点指定的供应商直调（sup 非空覆盖全局 tts.supplier）。
// v3.9.11：entry 非空时条目级接入优先（key 粒度=模型）且条目价优先；entry=nil 走供应商级 legacy。
func (s *Service) SynthesizeVia(ctx context.Context, sup string, entry *config.ModelEntry, req SynthReq) (SynthResp, error) {
        if sup == "" {
                sup = s.Supplier()
        }
        start := time.Now()
        pc := mergedTTSProvider(s.Cfg.Server().TTS.Providers[sup], entry)
        var (
                audio []byte
                mime  string
                err   error
        )
        switch sup {
        case "":
                err = fmt.Errorf("tts: 未配置云合成供应商（后台 → 工作流编排 → iv_tts 绑定云端条目；或选端侧条目走 App 本地合成）")
        case "mock":
                err = fmt.Errorf("tts: mock 供应商已移除（v3.9.13）——后台 → 工作流编排 → iv_tts 绑定真实云端条目")
        case "bytedance":
                audio, mime, err = synthBytedance(ctx, pc, req)
        case "aliyun":
                audio, mime, err = synthAliyun(ctx, pc, req)
        case "azure":
                audio, mime, err = synthAzure(ctx, pc, req)
        default:
                err = fmt.Errorf("tts: 未知供应商 %q（工作流 iv_tts 节点绑定条目或 tts.supplier）", sup)
        }
        out := SynthResp{LatencyMs: time.Since(start).Milliseconds()}
        if err == nil {
                if len(audio) == 0 {
                        err = fmt.Errorf("tts %s: 空响应", sup)
                } else {
                        out.Audio, out.Mime = audio, mime
                        costPerK := pc.CostYuanPerKiloChars
                        if entry != nil && entry.Pricing.TTSYuanPerKiloChars > 0 {
                                costPerK = entry.Pricing.TTSYuanPerKiloChars // 条目价优先
                        }
                        out.CostYuan = float64(len([]rune(req.Text))) / 1000 * costPerK
                }
        }
        s.log(req, sup, out, err)
        return out, err
}

// mergedTTSProvider 供应商级配置 × 条目级接入合并（条目优先；独立副本不动热更快照）
func mergedTTSProvider(pc config.TTSProviderCfg, entry *config.ModelEntry) config.TTSProviderCfg {
        if entry == nil {
                return pc
        }
        ep := entry.Endpoint
        if k := envKeyOf(ep.APIKeyEnv, ep.APIKey); k != "" {
                pc.APIKey = k // 字节 token / 阿里 key
                pc.Key = k    // azure 密钥
                pc.APIKeyEnv, pc.KeyEnv = "", ""
        }
        if ep.AppID != "" {
                pc.AppID = ep.AppID // 字节
        }
        if ep.Cluster != "" {
                pc.Cluster = ep.Cluster // 字节
        }
        if ep.Region != "" {
                pc.Region = ep.Region // azure
        }
        return pc
}

// envKeyOf 环境变量优先取密钥
func envKeyOf(envName, fallback string) string {
        if envName != "" {
                if v := os.Getenv(envName); v != "" {
                        return v
                }
        }
        return fallback
}

// Synthesize 统一入口：路由供应商 → 调用 → 落账（全局 tts.supplier）
func (s *Service) Synthesize(ctx context.Context, req SynthReq) (SynthResp, error) {
        return s.SynthesizeVia(ctx, "", nil, req)
}

/* ---------- 账本 ---------- */

// LogServe 三件套文件缓存命中时由调用方（interview 包）记录：零成本出声
func (s *Service) LogServe(req SynthReq, cached bool) {
        sup := s.Cfg.Server().TTS.Supplier
        pc := s.Cfg.Server().TTS.Providers[sup]
        cost := 0.0
        if !cached {
                cost = float64(len([]rune(req.Text))) / 1000 * pc.CostYuanPerKiloChars
        }
        _, _ = s.DB.Exec(`INSERT INTO tts_calls(account_id,supplier,voice,text_chars,audio_bytes,cached,latency_ms,cost_yuan,ok,trace_id,config_version,biz_type,biz_id,created_at)
                VALUES(?,?,?,?,?,?,?,?,1,?,?,?,?,?)`,
                req.Account, sup, req.Voice, len([]rune(req.Text)), 0, b2i(cached), 0, cost,
                fmt.Sprintf("%s|%s|%d", req.Stage, sup, time.Now().UnixMilli()), s.stamp(), req.BizType, req.BizID, time.Now().UTC().Format(time.RFC3339))
}

func (s *Service) log(req SynthReq, sup string, out SynthResp, callErr error) {
        ok := 1
        if callErr != nil {
                ok = 0
        }
        _, _ = s.DB.Exec(`INSERT INTO tts_calls(account_id,supplier,voice,text_chars,audio_bytes,cached,latency_ms,cost_yuan,ok,trace_id,config_version,biz_type,biz_id,created_at)
                VALUES(?,?,?,?,?,?,0,?,?,?,?,?,?)`,
                req.Account, sup, req.Voice, len([]rune(req.Text)), len(out.Audio), out.LatencyMs, out.CostYuan, ok,
                fmt.Sprintf("%s|%s|%d", req.Stage, sup, time.Now().UnixMilli()), s.stamp(), req.BizType, req.BizID, time.Now().UTC().Format(time.RFC3339))
        if callErr != nil {
                log.Printf("[tts] %s %s 失败: %v", sup, req.Stage, callErr)
        }
}

func b2i(b bool) int {
        if b {
                return 1
        }
        return 0
}
