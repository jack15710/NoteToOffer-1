package main

import (
	"fmt"
	"os"
	"path/filepath"

	"pivotpath/server/internal/pdfdoc"
	"pivotpath/server/internal/resumeexport"
)

func main() {
	if len(os.Args) < 5 {
		fmt.Fprintln(os.Stderr, "usage: pp-letter-render <fixture.json> <template> <targetPages> <out.pdf>")
		os.Exit(2)
	}
	fixture, tpl, out := os.Args[1], os.Args[2], os.Args[4]
	var target int
	fmt.Sscan(os.Args[3], &target)

	if err := pdfdoc.LoadCJKFont("../onekey/config/fonts/NotoSansSC.ttf"); err != nil {
		fmt.Fprintln(os.Stderr, "font:", err)
		os.Exit(1)
	}
	raw, err := os.ReadFile(fixture)
	if err != nil {
		fmt.Fprintln(os.Stderr, "read:", err)
		os.Exit(1)
	}
	r, err := resumeexport.ParseJSON(raw)
	if err != nil {
		fmt.Fprintln(os.Stderr, "parse:", err)
		os.Exit(1)
	}
	fit := resumeexport.RenderPDFAdaptive(r, tpl, target)
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "mkdir:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(out, fit.Data, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "write:", err)
		os.Exit(1)
	}
	fmt.Printf("fixture=%s tpl=%s target=%d pages=%d over=%v glyphs=%v\n", filepath.Base(fixture), tpl, target, fit.Pages, fit.OverLength, pdfdoc.CJKFontLoaded())
	fmt.Printf("style margin=%.1f line=%.2f body=%.2f small=%.2f gap=%.2f\n", fit.Style.Margin, fit.Style.LineHeight, fit.Style.BodySize, fit.Style.SmallSize, fit.Style.GapFactor)
	fmt.Printf("steps=%v\nout=%s bytes=%d\n", fit.Steps, out, len(fit.Data))
}
