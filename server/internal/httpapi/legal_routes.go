// legal_routes.go — 上架合规静态页（r70）：/legal/privacy 与 /legal/terms。
//
// 口径：
//   - 公开页面（无鉴权），服务端渲染，App 内用 SFSafariViewController 打开；
//   - 英文首发；版本号/生效日期显示在页顶；
//   - 内容默认嵌入二进制（空配置也能 200）；运营可直接改
//     <config>/legal/privacy.json / terms.json 热更新文案，无需重启/发版。
package httpapi

import (
	"embed"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

//go:embed legal_defaults/privacy.json legal_defaults/terms.json
var legalDefaults embed.FS

type legalSection struct {
	Heading    string   `json:"heading"`
	Paragraphs []string `json:"paragraphs,omitempty"`
	Bullets    []string `json:"bullets,omitempty"`
}

type legalDocument struct {
	Version       string         `json:"version"`
	EffectiveDate string         `json:"effective_date"`
	Title         string         `json:"title"`
	Intro         string         `json:"intro,omitempty"`
	Sections      []legalSection `json:"sections"`
}

func (s *Server) routesLegal() {
	s.mux.HandleFunc("GET /legal/privacy", s.handleLegalPage("privacy"))
	s.mux.HandleFunc("GET /legal/terms", s.handleLegalPage("terms"))
}

func (s *Server) handleLegalPage(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		doc, err := s.loadLegalDocument(kind)
		if err != nil {
			http.Error(w, "legal document unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "public, max-age=300")
		_, _ = w.Write([]byte(renderLegalHTML(kind, doc)))
	}
}

// loadLegalDocument 读取 <config>/legal/<kind>.json；缺失/非法时回退嵌入默认文档。
// 每次请求读文件，运营改文件后下一次打开即生效（无需重启）。
func (s *Server) loadLegalDocument(kind string) (legalDocument, error) {
	if s != nil && s.Cfg != nil {
		path := filepath.Join(s.Cfg.Dir(), "legal", kind+".json")
		if b, err := os.ReadFile(path); err == nil {
			var doc legalDocument
			if json.Unmarshal(b, &doc) == nil && validLegalDocument(doc) {
				return doc, nil
			}
		}
	}
	b, err := legalDefaults.ReadFile("legal_defaults/" + kind + ".json")
	if err != nil {
		return legalDocument{}, err
	}
	var doc legalDocument
	if err := json.Unmarshal(b, &doc); err != nil {
		return legalDocument{}, err
	}
	if !validLegalDocument(doc) {
		return legalDocument{}, fmt.Errorf("embedded legal document %s invalid", kind)
	}
	return doc, nil
}

func validLegalDocument(doc legalDocument) bool {
	return strings.TrimSpace(doc.Version) != "" &&
		strings.TrimSpace(doc.EffectiveDate) != "" &&
		strings.TrimSpace(doc.Title) != "" &&
		len(doc.Sections) > 0
}

func renderLegalHTML(kind string, doc legalDocument) string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">`)
	b.WriteString(`<meta name="robots" content="index,follow"><title>` + html.EscapeString(doc.Title) + ` · NoteToOffer</title>`)
	b.WriteString(`<style>
:root{color-scheme:light dark;--ink:#0f172a;--muted:#64748b;--line:#e2e8f0;--bg:#f8fafc;--card:#fff;--accent:#2563eb}
@media(prefers-color-scheme:dark){:root{--ink:#e2e8f0;--muted:#94a3b8;--line:#334155;--bg:#0f172a;--card:#111c33;--accent:#60a5fa}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--ink);font:16px/1.65 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,Helvetica,Arial,sans-serif}
main{max-width:780px;margin:0 auto;padding:28px 22px 56px}
header{padding:6px 0 18px;border-bottom:1px solid var(--line);margin-bottom:24px}
.brand{font-size:13px;letter-spacing:.08em;text-transform:uppercase;color:var(--accent);font-weight:700;margin-bottom:10px}
h1{font-size:30px;line-height:1.2;margin:0 0 10px}
.meta{color:var(--muted);font-size:14px}
.intro{background:var(--card);border:1px solid var(--line);border-radius:14px;padding:16px 18px;margin:0 0 22px}
section{margin:0 0 24px}h2{font-size:20px;line-height:1.3;margin:0 0 10px}p{margin:0 0 12px}
ul{margin:0 0 14px;padding-left:22px}li{margin:7px 0}
footer{margin-top:32px;padding-top:18px;border-top:1px solid var(--line);color:var(--muted);font-size:14px}
a{color:var(--accent);text-decoration:none}a:hover{text-decoration:underline}
.legal-nav{display:flex;gap:16px;flex-wrap:wrap;margin-top:10px}
</style></head><body><main>`)
	b.WriteString(`<header><div class="brand">NoteToOffer</div><h1>` + html.EscapeString(doc.Title) + `</h1>`)
	b.WriteString(`<div class="meta">Version ` + html.EscapeString(doc.Version) + ` · Effective date ` + html.EscapeString(doc.EffectiveDate) + `</div>`)
	b.WriteString(`<div class="legal-nav">`)
	if kind == "privacy" {
		b.WriteString(`<a href="/legal/terms">Terms of Service</a>`)
	} else {
		b.WriteString(`<a href="/legal/privacy">Privacy Policy</a>`)
	}
	b.WriteString(`</div></header>`)
	if strings.TrimSpace(doc.Intro) != "" {
		b.WriteString(`<div class="intro">` + html.EscapeString(doc.Intro) + `</div>`)
	}
	for _, sec := range doc.Sections {
		b.WriteString(`<section><h2>` + html.EscapeString(sec.Heading) + `</h2>`)
		for _, p := range sec.Paragraphs {
			b.WriteString(`<p>` + html.EscapeString(p) + `</p>`)
		}
		if len(sec.Bullets) > 0 {
			b.WriteString(`<ul>`)
			for _, it := range sec.Bullets {
				b.WriteString(`<li>` + html.EscapeString(it) + `</li>`)
			}
			b.WriteString(`</ul>`)
		}
		b.WriteString(`</section>`)
	}
	b.WriteString(`<footer>NoteToOffer · <a href="mailto:support@notetooffer.com">support@notetooffer.com</a> · This page is provided in English. If you need a translation, contact support.</footer>`)
	b.WriteString(`</main></body></html>`)
	return b.String()
}
