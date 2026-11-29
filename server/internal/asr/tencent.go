// tencent.go — 腾讯云录音文件识别 2.0（bigmodel 引擎；移植自 alpha14 面试主控模块 asr/tencent.go）。
// 协议：POST https://asr.tencentcloudapi.com（TC3-HMAC-SHA256 签名，标准库实现零外部依赖）
//   X-TC-Action: CreateRecTask（音频 base64 内联）→ 轮询 DescribeTaskStatus 至 Status=2 取转写。
package asr

import (
        "bytes"
        "context"
        "crypto/hmac"
        "crypto/sha256"
        "encoding/base64"
        "encoding/hex"
        "encoding/json"
        "fmt"
        "io"
        "net/http"
        "os"
        "regexp"
        "strconv"
        "strings"
        "time"

        "pivotpath/server/internal/config"
)

const tencentHost = "asr.tencentcloudapi.com"

func transcribeTencent(ctx context.Context, pc config.ASRProviderCfg, audio []byte, mime string) (string, error) {
        key := pc.SecretKey
        if pc.SecretKeyEnv != "" {
                if v := os.Getenv(pc.SecretKeyEnv); v != "" {
                        key = v
                }
        }
        if pc.SecretID == "" || key == "" {
                return "", fmt.Errorf("asr tencent: 缺少凭据（编辑 ASR 条目填 SecretId + SecretKey；或供应商级 asr.providers.tencent）")
        }
        t := &tencentASR{
                secretID: pc.SecretID, secretKey: key,
                region: pc.Region, engine: orStr(pc.Engine, "16k_zh_bigmodel"),
                hc: &http.Client{Timeout: 30 * time.Second},
        }
        payload := map[string]any{
                "EngineModelType": t.engine,
                "SourceType":      1,
                "Data":            base64.StdEncoding.EncodeToString(audio),
                "DataLen":         len(audio),
                "Format":          tencentFormatFromMime(mime),
                "ResTextFormat":   0,
        }
        var created struct {
                Data struct {
                        TaskId int64 `json:"TaskId"`
                } `json:"Data"`
        }
        if err := t.call(ctx, "CreateRecTask", payload, &created); err != nil {
                return "", err
        }
        if created.Data.TaskId == 0 {
                return "", fmt.Errorf("asr tencent: 建任务响应缺 TaskId")
        }
        deadline := time.Now().Add(60 * time.Second)
        for {
                var st struct {
                        Data struct {
                                Status   int    `json:"Status"`
                                Result   string `json:"Result"`
                                ErrorMsg string `json:"ErrorMsg"`
                        } `json:"Data"`
                }
                if err := t.call(ctx, "DescribeTaskStatus", map[string]any{"TaskId": created.Data.TaskId}, &st); err != nil {
                        return "", err
                }
                switch st.Data.Status {
                case 2:
                        return cleanTencentText(st.Data.Result), nil
                case 3:
                        return "", fmt.Errorf("asr tencent: 任务失败 %s", st.Data.ErrorMsg)
                }
                if time.Now().After(deadline) {
                        return "", fmt.Errorf("asr tencent: 轮询超时（task=%d）", created.Data.TaskId)
                }
                select {
                case <-ctx.Done():
                        return "", ctx.Err()
                case <-time.After(2 * time.Second):
                }
        }
}

func orStr(v, def string) string {
        if v != "" {
                return v
        }
        return def
}

type tencentASR struct {
        secretID, secretKey, region, engine string
        hc                                  *http.Client
}

type tcResponse struct {
        Response struct {
                Data   json.RawMessage `json:"Data"`
                Error  *struct {
                        Code    string `json:"Code"`
                        Message string `json:"Message"`
                } `json:"Error"`
        } `json:"Response"`
}

func (t *tencentASR) call(ctx context.Context, action string, params map[string]any, out any) error {
        body, err := json.Marshal(params)
        if err != nil {
                return err
        }
        req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+tencentHost+"/", bytes.NewReader(body))
        if err != nil {
                return err
        }
        ts := time.Now().Unix()
        date := time.Unix(ts, 0).UTC().Format("2006-01-02")
        contentType := "application/json; charset=utf-8"
        req.Header.Set("Content-Type", contentType)
        req.Header.Set("Host", tencentHost)
        req.Header.Set("X-TC-Action", action)
        req.Header.Set("X-TC-Timestamp", strconv.FormatInt(ts, 10))
        req.Header.Set("X-TC-Version", "2019-06-14")
        if t.region != "" {
                req.Header.Set("X-TC-Region", t.region)
        }
        req.Header.Set("Authorization", t.sign(date, ts, contentType, body))

        resp, err := t.hc.Do(req)
        if err != nil {
                return err
        }
        defer resp.Body.Close()
        raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
        if resp.StatusCode != http.StatusOK {
                return fmt.Errorf("asr tencent http %d: %.200s", resp.StatusCode, string(raw))
        }
        var env tcResponse
        if err := json.Unmarshal(raw, &env); err != nil {
                return fmt.Errorf("asr tencent 响应解析失败: %w", err)
        }
        if env.Response.Error != nil {
                return fmt.Errorf("asr tencent %s: %s", env.Response.Error.Code, env.Response.Error.Message)
        }
        if len(env.Response.Data) > 0 {
                return json.Unmarshal(env.Response.Data, out)
        }
        return nil
}

// sign TC3-HMAC-SHA256（密钥链：SecretDate → SecretService → SecretSigning）
func (t *tencentASR) sign(date string, ts int64, contentType string, payload []byte) string {
        const service = "asr"
        hDate := hmac.New(sha256.New, []byte("TC3"+t.secretKey))
        hDate.Write([]byte(date))
        hService := hmac.New(sha256.New, hDate.Sum(nil))
        hService.Write([]byte(service))
        hSigning := hmac.New(sha256.New, hService.Sum(nil))
        hSigning.Write([]byte("tc3_request"))

        payloadHash := sha256.Sum256(payload)
        canonicalRequest := strings.Join([]string{
                "POST", "/", "",
                "content-type:" + contentType + "\nhost:" + tencentHost + "\n",
                "content-type;host",
                hex.EncodeToString(payloadHash[:]),
        }, "\n")
        crHash := sha256.Sum256([]byte(canonicalRequest))
        stringToSign := strings.Join([]string{
                "TC3-HMAC-SHA256",
                strconv.FormatInt(ts, 10),
                date + "/" + service + "/tc3_request",
                hex.EncodeToString(crHash[:]),
        }, "\n")
        hSig := hmac.New(sha256.New, hSigning.Sum(nil))
        hSig.Write([]byte(stringToSign))
        return fmt.Sprintf("TC3-HMAC-SHA256 Credential=%s/%s/%s/tc3_request, SignedHeaders=content-type;host, Signature=%s",
                t.secretID, date, service, hex.EncodeToString(hSig.Sum(nil)))
}

// tcTimestampRe 清洗 ResTextFormat=0 的 [0:1.640,0:3.120,0]. 前缀
var tcTimestampRe = regexp.MustCompile(`\[\d+:\d+(?:\.\d+)?,\d+:\d+(?:\.\d+)?,\d+\]\.?\s*`)

func cleanTencentText(s string) string {
        s = tcTimestampRe.ReplaceAllString(s, "")
        s = strings.ReplaceAll(s, "\r", "\n")
        lines := []string{}
        for _, ln := range strings.Split(s, "\n") {
                if ln = strings.TrimSpace(ln); ln != "" {
                        lines = append(lines, ln)
                }
        }
        return strings.Join(lines, "")
}

// tencentFormatFromMime mime → 腾讯 Format 参数（alpha14 同源）
func tencentFormatFromMime(mime string) string {
        mime = strings.ToLower(strings.TrimSpace(mime))
        switch {
        case strings.Contains(mime, "webm"):
                return "webm"
        case strings.Contains(mime, "mp4"), strings.Contains(mime, "m4a"), strings.Contains(mime, "aac"):
                return "m4a"
        case strings.Contains(mime, "mpeg"), strings.Contains(mime, "mp3"):
                return "mp3"
        case strings.Contains(mime, "ogg"), strings.Contains(mime, "opus"):
                return "ogg"
        default:
                return "wav"
        }
}
