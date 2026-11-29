#!/usr/bin/env python3
"""v9.15.3：裁剪 Noto CJK 字体中的康熙部首/CJK 兼容区 cmap。

原因：PingFang/Noto 会把「人/工/高/网」等汉字与康熙部首（U+2F08/U+2F2F/...）
映射到同一字形。iOS UIGraphicsPDFRenderer 子集化时 ToUnicode 反向选到部首码位，
导出的 PDF 文本层变成「个⼈/⼯作/⾼校/⽹络」，ATS 解析失败。

做法：删除 cmap 中 U+2E80–U+2FFF、U+F900–U+FAFF、U+FE30–U+FE4F 的映射；
字形保留，标准汉字码位保留，反向映射唯一。

用法（需要 fonttools）：
  python3 ios/scripts/trim-noto-cmap.py ios/PivotPath/Resources/Fonts/NotoSansCJKsc-Regular.otf
注意：原字体请先备份；本仓库已使用裁剪后的字体，勿用原版覆盖。
"""
import sys
from fontTools.ttLib import TTFont

def main(path: str) -> None:
    f = TTFont(path)
    removed = 0
    for table in f["cmap"].tables:
        if not table.isUnicode():
            continue
        for cp in list(table.cmap):
            if 0x2E80 <= cp <= 0x2FFF or 0xF900 <= cp <= 0xFAFF or 0xFE30 <= cp <= 0xFE4F:
                del table.cmap[cp]
                removed += 1
    f.save(path)
    print(f"removed {removed} cmap entries -> {path}")

if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit("usage: trim-noto-cmap.py <NotoSansCJKsc-Regular.otf>")
    main(sys.argv[1])
