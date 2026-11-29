// Package asr 语音识别供应商网关（v3.5：腾讯云 / Azure；v3.9.13 无 mock 纪律版）。
//
// 需求口径：ASR 平时全部端侧（SFSpeechRecognizer，零成本）；
// 云 ASR 只在两类场景启用——① 高品质冲刺包（单次收费、后台处理）；
// ② 管理后台的试听/诊断。供应商由 server.json asr.supplier 热切换，密钥 env 优先。
//
// 纪律（coldstart 同源）：每次调用落 asr_calls 账本（运营分析取数）；
// 失败由调用方降级（"没听清，再说一次"→ 两次失败跳过该题记 untranscribed）。
package asr

import (
        "context"
        "database/sql"
        "fmt"
        "log"
        "os"
        "time"

        "pivotpath/server/internal/config"
)

// TranscribeReq 转写请求
type TranscribeReq struct {
        Audio   []byte
        Mime    string // audio/wav | audio/mp4 | ...（腾讯 FormatFromMime 映射）
        Stage   string // sprint | admin_test | live_answer
        Account string
        BizType string // v3.5.1 业务归因（interview 等；每场成本核算）
        BizID   string // 面试 sid 等
}

// TranscribeResp 转写结果 + 计量
type TranscribeResp struct {
        Text      string
        LatencyMs int64
        AudioMs   int // 音频时长估算（成本核算用）
        CostYuan  float64
}

// Service ASR 网关
type Service struct {
        DB  *sql.DB
        Cfg *config.Manager
        // VersionStamp 当前生效配置版本 id（cfgver 注入；账本按版本核算用）
        VersionStamp func() int64
}

// New 构造
func New(db *sql.DB, cfg *config.Manager) *Service { return &Service{DB: db, Cfg: cfg} }

// Supplier 当前供应商
func (s *Service) Supplier() string { return s.Cfg.Server().ASR.Supplier }

// TranscribeVia v3.9：按工作流节点指定的供应商直调（sup 非空覆盖全局 asr.supplier；
// 作答转写节点绑定了云端条目时走这里——绑定即用户意图）。sup="" 时供应商级核算字段照常取全局。
// v3.9.11：entry 非空时条目级接入优先（key 粒度=模型——同一供应商多 key 各条目各配各的）
// 且条目价优先（asr_yuan_per_hour）；entry=nil 走供应商级 legacy。
func (s *Service) TranscribeVia(ctx context.Context, sup string, entry *config.ModelEntry, req TranscribeReq) (TranscribeResp, error) {
        if sup == "" {
                sup = s.Supplier()
        }
        start := time.Now()
        pc := mergedASRProvider(s.Cfg.Server().ASR.Providers[sup], entry)
        var (
                text string
                err  error
        )
        switch sup {
        case "":
                err = fmt.Errorf("asr: 未配置云识别供应商（后台 → 工作流编排 → iv_asr 绑定云端条目；或选端侧条目走 App 本地识别）")
        case "mock":
                err = fmt.Errorf("asr: mock 供应商已移除（v3.9.13）——后台 → 工作流编排 → iv_asr 绑定真实云端条目")
        case "tencent":
                text, err = transcribeTencent(ctx, pc, req.Audio, req.Mime)
        case "azure":
                text, err = transcribeAzure(ctx, pc, req.Audio)
        default:
                err = fmt.Errorf("asr: 未知供应商 %q（工作流 iv_asr 节点绑定条目或 asr.supplier）", sup)
        }
        out := TranscribeResp{
                LatencyMs: time.Since(start).Milliseconds(),
                AudioMs:   audioMsOf(req.Audio),
        }
        if err == nil {
                out.Text = text
        }
        costPerHour := pc.CostYuanPerHour
        if entry != nil && entry.Pricing.ASRYuanPerHour > 0 {
                costPerHour = entry.Pricing.ASRYuanPerHour // 条目价优先（运营台可逐条目编辑）
        }
        out.CostYuan = float64(out.AudioMs) / 3600000 * costPerHour
        s.log(req, sup, out, err)
        return out, err
}

// mergedASRProvider 供应商级配置 × 条目级接入合并（条目优先；返回独立副本不动热更快照）。
// 密钥解析后清空 env 字段——条目级已优先，防止供应商级 env 反向覆盖。
func mergedASRProvider(pc config.ASRProviderCfg, entry *config.ModelEntry) config.ASRProviderCfg {
        if entry == nil {
                return pc
        }
        ep := entry.Endpoint
        if k := envKeyOf(ep.APIKeyEnv, ep.APIKey); k != "" {
                pc.Key = k       // azure 订阅密钥
                pc.SecretKey = k // 腾讯 SecretKey
                pc.KeyEnv, pc.SecretKeyEnv = "", ""
        }
        if ep.SecretID != "" {
                pc.SecretID = ep.SecretID // 腾讯 SecretId（与 SecretKey 成对）
        }
        if ep.Region != "" {
                pc.Region = ep.Region // azure 区域 / 腾讯可选
        }
        return pc
}

// envKeyOf 环境变量优先取密钥（与 llm 包 envKey 同语义）
func envKeyOf(envName, fallback string) string {
        if envName != "" {
                if v := os.Getenv(envName); v != "" {
                        return v
                }
        }
        return fallback
}

// Transcribe 统一入口：路由供应商 → 调用 → 落账（全局 asr.supplier）
func (s *Service) Transcribe(ctx context.Context, req TranscribeReq) (TranscribeResp, error) {
        return s.TranscribeVia(ctx, "", nil, req)
}

/* ---------- 账本 ---------- */

func (s *Service) log(req TranscribeReq, sup string, out TranscribeResp, callErr error) {
        trace := fmt.Sprintf("%s|%s|%d", req.Stage, sup, time.Now().UnixMilli())
        ok := 1
        if callErr != nil {
                ok = 0
                out.Text = ""
        }
        ver := int64(0)
        if s.VersionStamp != nil {
                ver = s.VersionStamp()
        }
        _, _ = s.DB.Exec(`INSERT INTO asr_calls(account_id,supplier,stage,audio_bytes,audio_ms,text_chars,latency_ms,cost_yuan,ok,trace_id,config_version,biz_type,biz_id,created_at)
                VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
                req.Account, sup, req.Stage, len(req.Audio), out.AudioMs, len([]rune(out.Text)), out.LatencyMs, out.CostYuan, ok, trace, ver, req.BizType, req.BizID, time.Now().UTC().Format(time.RFC3339))
        if callErr != nil {
                log.Printf("[asr] %s %s 失败: %v", sup, req.Stage, callErr)
        }
}

/* ---------- 工具 ---------- */

// audioMsOf 音频时长估算：16k 16bit mono PCM 假设（与我们的录音管线一致）
func audioMsOf(audio []byte) int {
        if len(audio) < 44 {
                return len(audio) * 2 / 16 // 8k mono 粗估兜底
        }
        return len(audio) / 32 // 16000 samples/s × 2 bytes = 32000 B/s
}
