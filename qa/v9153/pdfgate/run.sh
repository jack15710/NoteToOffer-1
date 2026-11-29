#!/usr/bin/env bash
# v9.15.3：PDF 文本层质量门单测（直接编译 ios/PivotPath/Core/PDFText.swift，对真实 PDF 断言）。
# 用法：bash qa/v9153/pdfgate/run.sh <标准.pdf> <腾讯.pdf> [...]
set -eu
ROOT="$(cd "$(dirname "$0")/../../.." && pwd)"
OUT=$(mktemp -d)
swiftc -parse-as-library -O "$ROOT/ios/PivotPath/Core/PDFText.swift" "$(dirname "$0")/main.swift" -o "$OUT/pdfgate"
"$OUT/pdfgate" "$@"
