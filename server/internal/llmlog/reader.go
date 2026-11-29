// Package llmlog 读取 data/llm_logs 下的调用留证（body/res 成对文件），
// 供运营后台「LLM 调用」页按日期/槽位筛选，并查看每次调用的请求与响应全文。
//
// 文件格式（由 internal/llm.CallLogger 写入）：
//
//	data/llm_logs/YYYY-MM-DD/{HHMMSSmmm}_{slot}_a{n}_body.json   纯请求体
//	data/llm_logs/YYYY-MM-DD/{HHMMSSmmm}_{slot}_a{n}_res.json   结果元数据 + content
package llmlog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Root 留证根目录（data/llm_logs）。
func Root(dataDir string) string { return filepath.Join(dataDir, "llm_logs") }

// Entry 一次调用的摘要（列表页/JSON API 用）。
type Entry struct {
	Date         string `json:"date"`
	Base         string `json:"base"` // 文件名前缀（body/res 共用）
	Slot         string `json:"slot"`
	Model        string `json:"model"`
	Provider     string `json:"provider,omitempty"`
	Attempt      int    `json:"attempt"`
	StartedAt    string `json:"started_at"`
	DurationMS   int64  `json:"duration_ms"`
	TokensIn     int    `json:"tokens_in"`
	TokensOut    int    `json:"tokens_out"`
	HTTPStatus   int    `json:"http_status"`
	FinishReason string `json:"finish_reason"`
	ContentChars int    `json:"content_chars"`
	Truncated    bool   `json:"truncated"`
	OK           bool   `json:"ok"`
}

// Detail 单次调用全文。
type Detail struct {
	Entry
	BodyFile     string `json:"body_file"`
	RequestJSON  string `json:"request_json"`
	ResponseJSON string `json:"response_json"`
	Content      string `json:"content"`
	Curl         string `json:"curl"`
}

// Dates 列出有留证的日期（倒序）。
func Dates(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, e := range entries {
		if e.IsDir() && len(e.Name()) == 10 {
			out = append(out, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out
}

// resFile 磁盘上的 res 结构（只取需要的字段）。
type resFile struct {
	Slot         string `json:"slot"`
	Model        string `json:"model"`
	Provider     string `json:"provider"`
	Attempt      int    `json:"attempt"`
	StartedAt    string `json:"started_at"`
	DurationMS   int64  `json:"duration_ms"`
	TokensIn     int    `json:"tokens_in"`
	TokensOut    int    `json:"tokens_out"`
	HTTPStatus   int    `json:"http_status"`
	FinishReason string `json:"finish_reason"`
	ContentChars int    `json:"content_chars"`
	Truncated    bool   `json:"truncated"`
	Content      string `json:"content"`
	BodyFile     string `json:"body_file"`
	Curl         string `json:"curl"`
}

func parseRes(path, date, base string) (Entry, resFile, error) {
	var r resFile
	b, err := os.ReadFile(path)
	if err != nil {
		return Entry{}, r, err
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return Entry{}, r, err
	}
	ok := r.HTTPStatus == 200 && r.Truncated == false && r.FinishReason != "error"
	if r.HTTPStatus == 0 { // 网络层失败没拿到状态码
		ok = false
	}
	e := Entry{
		Date: date, Base: base, Slot: r.Slot, Model: r.Model, Provider: r.Provider,
		Attempt: r.Attempt, StartedAt: r.StartedAt, DurationMS: r.DurationMS,
		TokensIn: r.TokensIn, TokensOut: r.TokensOut, HTTPStatus: r.HTTPStatus,
		FinishReason: r.FinishReason, ContentChars: r.ContentChars,
		Truncated: r.Truncated, OK: ok,
	}
	return e, r, nil
}

// List 读取某天的调用摘要（按时间倒序），slot 非空则按槽位过滤，limit<=0 = 200。
func List(root, date, slot string, limit int) ([]Entry, error) {
	dayDir := filepath.Join(root, date)
	entries, err := os.ReadDir(dayDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []Entry{}, nil
		}
		return nil, err
	}
	if limit <= 0 {
		limit = 200
	}
	slot = strings.TrimSpace(strings.ToUpper(slot))
	out := []Entry{}
	for _, de := range entries {
		name := de.Name()
		if !strings.HasSuffix(name, "_res.json") {
			continue
		}
		base := strings.TrimSuffix(name, "_res.json")
		e, _, perr := parseRes(filepath.Join(dayDir, name), date, base)
		if perr != nil {
			continue
		}
		if slot != "" && !strings.Contains(strings.ToUpper(e.Slot), slot) {
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartedAt != out[j].StartedAt {
			return out[i].StartedAt > out[j].StartedAt
		}
		return out[i].Base > out[j].Base
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// safeBase 防目录穿越：只允许文件名（无分隔符、无 ..）。
func safeBase(base string) (string, error) {
	base = strings.TrimSpace(base)
	if base == "" || strings.ContainsAny(base, `/\\`) || strings.Contains(base, "..") {
		return "", fmt.Errorf("非法 base")
	}
	return base, nil
}

// Load 读取单次调用全文（请求体 + 响应 + content + curl）。
func Load(root, date, base string) (*Detail, error) {
	base, err := safeBase(base)
	if err != nil {
		return nil, err
	}
	if len(date) != 10 || strings.ContainsAny(date, `/\\`) {
		return nil, fmt.Errorf("非法日期")
	}
	dayDir := filepath.Join(root, date)
	e, r, err := parseRes(filepath.Join(dayDir, base+"_res.json"), date, base)
	if err != nil {
		return nil, err
	}
	d := &Detail{Entry: e, BodyFile: r.BodyFile, Content: r.Content, Curl: r.Curl}
	// 请求体：body_file 为文件名时拼当天目录；落盘原文直接给（前端格式化）。
	reqName := r.BodyFile
	if reqName == "" {
		reqName = base + "_body.json"
	}
	if !strings.ContainsAny(reqName, `/\\`) {
		if b, rerr := os.ReadFile(filepath.Join(dayDir, reqName)); rerr == nil {
			d.RequestJSON = string(b)
		}
	}
	if b, merr := json.MarshalIndent(r, "", "  "); merr == nil {
		d.ResponseJSON = string(b)
	}
	return d, nil
}

// PrettyJSON 尽量格式化 JSON；失败原样返回（模型偶发输出非严格 JSON）。
func PrettyJSON(s string) string {
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return s
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return s
	}
	return string(b)
}

// Clip 截断超长文本（页面展示用，保留头尾）。
func Clip(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	head := max * 2 / 3
	tail := max - head
	return s[:head] + fmt.Sprintf("\n…（已截断 %d 字节，看文件或点「全文」）…\n", len(s)-max) + s[len(s)-tail:]
}
