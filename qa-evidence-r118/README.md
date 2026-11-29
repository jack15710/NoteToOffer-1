# qa-evidence-r118 — 打印模板 v3（北美 Letter）+ ATS Letter

> 数据：真实改写 `rw_33dfdd724e769142`（中文内容，英文排版同样验证过）；
> 应届用 `design/fixtures/newgrad-us.json`（标准美国本科应届简历，8 板块）。
> 纸张：**Letter 215.9×279.4mm（612×792pt）**，北美默认。

## 1. ATS 版（单栏，服务端 PDF）

| 文件 | 说明 |
|---|---|
| `ats-letter-p1.png` / `ats-letter-p2.png` | `preview.pdf?template_id=t01` 迁到 Letter 后的两页；MediaBox 612×792，X-Pp-Pages=2 |

附带修掉的 3 个 bug（见 `PACKAGE-MANIFEST-r118.txt`）：粗体标签 AFM 真宽、英文标签半角冒号、标签/页脚独有汉字未进字体子集。

## 2. 打印版（HTML 设计模板，客户端 A4/Letter PDF）

本轮把打印版从"浏览器自由分页"改成**引擎控页**：`target_pages` 决定 1 页或 2 页，
每页固定尺寸 + `overflow:hidden` + `break-after:page`，侧栏只在指定的页出现。

| 文件 | 模板 | 状态 |
|---|---|---|
| `print-rail-p1.png` / `print-rail-p2.png` | **The Rail**（executive_sidebar） | 2 页 97.8% / 97.8%，底部 5.5 / 5.5mm |
| `print-board-brief-p1.png` | **Board Brief**（bold_header_burgundy） | 两栏栏目级，遮一栏可独立阅读 |
| `print-navy-copper-p1.png` | **Navy & Copper**（kimi_navy_copper_sidebar） | 深色牌 + 铜色抽屉线 |
| `print-editorial-p1.png` | **Editorial** | 衬线报头 + 首字下沉 + 双栏 |
| `print-swiss-grid-p1.png` | **Swiss Grid**（modern_grid） | 零线条 + 15pt 浅灰大数字 |
| `print-rail-newgrad-us-p1.png` | The Rail · 应届 1 页 | 8 板块全在一页 |
| `print-bookman-newgrad-us-p1.png` | Bookman · 应届 1 页 | 哈佛式单栏 |
| `print-sidebar-p1.png` / `print-sidebar-p2.png` | **旧版（v2）** 存档对照 | 第 2 页跨页深色块的反例 |

## 3. 验收口径

- 6 条机器门槛（页数/字号/边距/续页头+页码/填充/深色面积）全过：见 `design/screenshots/<id>-p<N>-<fixture>/metrics.json`
- 人工否决项：阅读顺序（双栏栏目自洽）、孤块（任何线/块/留白能说出属于哪个结构）
- 复跑命令：`./design/shot.sh <id> --pages 1|2 --fixture real-en|short-en|newgrad-us`

## 4. 本轮未完成

20 套里 **11 套**达标并上线；**9 套**留在 `onekey/config/print-templates/_wip/`
（`bold_header` / `timeline` / `teal` / `coral_lines` / `rose_block` / `turquoise` /
`orange` / `brown_gold` / `plum_band`），这些 id 自动回落到旧渲染器，**产品仍有 20 个可用模板**。
r119 继续：先补 `.dense/.denser` 全页生效 + 1 页字阶，再逐套过 gate。
