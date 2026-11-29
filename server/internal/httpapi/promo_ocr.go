// promo_ocr.go — r127：自建 OCR（tesseract 命令行，异步/不实时）。
//
// 设计：量小、非实时。服务器若未安装 tesseract，则跳过 OCR，claim 保持 pending 走人工审核。
// 安装：macOS `brew install tesseract tesseract-lang`；Debian `apt install tesseract-ocr tesseract-ocr-chi-sim`。
package httpapi

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// promoOCRAvailable 报告本机是否可用 tesseract。
func promoOCRAvailable() bool {
	_, err := exec.LookPath("tesseract")
	return err == nil
}

// promoOCRImage 对单张图片做 OCR，返回文本（失败返回空串）。
func promoOCRImage(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tesseract", path, "stdout", "-l", "chi_sim+eng").Output()
	if err != nil {
		// 退回仅英文，避免缺少中文语言包时整个失败
		out, err = exec.CommandContext(ctx, "tesseract", path, "stdout").Output()
		if err != nil {
			return ""
		}
	}
	return strings.TrimSpace(string(out))
}

// promoOCRPostText 合并多张截图文本。
func promoOCRPostText(paths []string) string {
	parts := make([]string, 0, len(paths))
	for _, p := range paths {
		if t := promoOCRImage(p); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n")
}

// promoPostLooksValid 预审：正文达到最低字数要求（>=100 字）即认为像一条真实帖子。
func promoPostLooksValid(text string) bool {
	runes := []rune(strings.TrimSpace(text))
	return len(runes) >= 100
}
