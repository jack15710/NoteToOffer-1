// tplrender — 打印模板离线渲染器（不需要服务端 / DB / 端口）。
//
// 用法（在 server/ 目录）：
//
//	go run ./cmd/tplrender -id _scaffold -fixture real-en -paper letter -pages 2 \
//	  -tpl-dir ../onekey/config/print-templates -out /tmp/e1/a.html
//
// -fixture 读 design/fixtures/<name>.json（Resume map 形状，resumeexport.ParseJSON 能吃）；
// -tpl-dir 不传时引擎自己从 cwd 向上找 onekey/config/print-templates（与线上 /visual 一致）。
// 输出是完整 HTML 文档，交给 Chrome --headless --print-to-pdf 即是打印版 PDF。
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"pivotpath/server/internal/resumeexport"
)

func main() {
	id := flag.String("id", "_scaffold", "print template id (onekey/config/print-templates/<id>.css)")
	fixture := flag.String("fixture", "real-en", "fixture name under design/fixtures (or a .json path)")
	paper := flag.String("paper", "letter", "paper: letter|a4")
	pages := flag.Int("pages", 2, "target pages: 1|2")
	tplDir := flag.String("tpl-dir", "", "print template dir (default: auto-discover onekey/config/print-templates)")
	out := flag.String("out", "", "output HTML path (default: stdout)")
	lang := flag.String("lang", "", "language: en|zh (default: infer from resume)")
	flag.Parse()

	fixturePath, err := resolveFixture(*fixture)
	if err != nil {
		fail(err.Error())
	}
	raw, err := os.ReadFile(fixturePath)
	if err != nil {
		fail("read fixture: " + err.Error())
	}
	r, err := resumeexport.ParseJSON(raw)
	if err != nil {
		fail("parse fixture " + fixturePath + ": " + err.Error())
	}

	target := resumeexport.NormalizeTargetPages(*pages)
	paperID := resumeexport.NormalizePrintPaper(*paper)
	langID := strings.TrimSpace(*lang)
	if langID == "" {
		langID = resumeexport.VisualLanguage(r, "")
	}
	langID = resumeexport.NormalizePrintLang(langID)

	tplDirAbs := ""
	if strings.TrimSpace(*tplDir) != "" {
		tplDirAbs, err = filepath.Abs(*tplDir)
		if err != nil {
			fail("bad -tpl-dir: " + err.Error())
		}
		if st, err := os.Stat(tplDirAbs); err != nil || !st.IsDir() {
			fail("tpl dir not found: " + tplDirAbs)
		}
		if err := os.Setenv("PP_PRINT_TPL_DIR", tplDirAbs); err != nil {
			fail("setenv: " + err.Error())
		}
	}
	if !resumeexport.PrintTemplateAvailable(*id) {
		fail(fmt.Sprintf("print template %q not found (looked in %s); pass -tpl-dir", *id, templateDirHint(tplDirAbs)))
	}

	htmlDoc := resumeexport.RenderPrintHTML(r, *id, paperID, langID, target)
	if htmlDoc == "" {
		fail(fmt.Sprintf("template %q missing css; nothing rendered", *id))
	}

	if strings.TrimSpace(*out) == "" {
		if _, err := os.Stdout.WriteString(htmlDoc); err != nil {
			fail("write stdout: " + err.Error())
		}
		fmt.Fprintf(os.Stderr, "id=%s fixture=%s paper=%s pages=%d lang=%s bytes=%d\n",
			*id, filepath.Base(fixturePath), paperID, target, langID, len(htmlDoc))
		return
	}
	outAbs, err := filepath.Abs(*out)
	if err != nil {
		fail("bad -out: " + err.Error())
	}
	if err := os.MkdirAll(filepath.Dir(outAbs), 0o755); err != nil {
		fail("mkdir: " + err.Error())
	}
	if err := os.WriteFile(outAbs, []byte(htmlDoc), 0o644); err != nil {
		fail("write out: " + err.Error())
	}
	fmt.Fprintf(os.Stderr, "id=%s fixture=%s paper=%s pages=%d lang=%s bytes=%d out=%s\n",
		*id, filepath.Base(fixturePath), paperID, target, langID, len(htmlDoc), outAbs)
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "tplrender: "+msg)
	os.Exit(1)
}

// resolveFixture 支持 "real-en" 与 "/abs/path.json" 两种写法。
func resolveFixture(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("empty -fixture")
	}
	if strings.ContainsAny(name, `/\`) || strings.HasSuffix(strings.ToLower(name), ".json") {
		if st, err := os.Stat(name); err == nil && !st.IsDir() {
			return filepath.Abs(name)
		}
	}
	base := name
	if !strings.HasSuffix(strings.ToLower(base), ".json") {
		base += ".json"
	}
	if p := findUpPath("design/fixtures/" + base); p != "" {
		return p, nil
	}
	return "", fmt.Errorf("fixture %q not found under design/fixtures (pass a .json path)", name)
}

// findUpPath 从 cwd 向上最多 8 层找相对路径。
func findUpPath(rel string) string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for i := 0; i < 8; i++ {
		p := filepath.Join(dir, rel)
		if _, err := os.Stat(p); err == nil {
			return p
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

func templateDirHint(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if p := findUpPath("onekey/config/print-templates"); p != "" {
		return p
	}
	return "(auto: onekey/config/print-templates)"
}
