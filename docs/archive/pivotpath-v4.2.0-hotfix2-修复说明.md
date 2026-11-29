# PivotPath v4.2.0-hotfix2 修复说明（第二轮编译排障）

- **日期**：2026-11-05
- **触发**：hotfix1 后用户仍报 4 类错误（Kit:336 `.italic`、Live:470 不可变赋值、Live:389:17 与 307:30 「Cannot use mutating member」）
- **Swift 代码内容与 hotfix1 完全一致**（逐字节相同）——hotfix2 的价值在排障指引与防混搭交付，不在新代码

---

## 一、本轮诊断（先说结论）

你正在编译的文件夹处于**新旧混搭 + 手改**状态：

| 报错 | 证据 | 结论 |
|---|---|---|
| MinutesSection 的错误全部消失 | 该文件已被换成修复版 | ✅ 已生效 |
| Kit:336 仍报 `.italic` | 该行修复版是 `PP.font(13).italic()`，不可能报此错 | ❌ 还是旧版文件 |
| Live:470 仍报不可变赋值 | 修复版第 67 行是 `nonmutating set`，第 470 行不可能报错 | ❌ 还是旧版文件 |
| Live:389:17 / 307:30 报「Cannot use mutating member」 | 交付版全文件 **0 个 `mutating func`**；`apply(box)`（389）和 `goMinutes()`（307）都是普通方法，只有方法本身带 `mutating` 才会报此错 | ❌ 该文件被手改过（加了 `mutating` 关键字） |

**389/307 的来源**：在原始错误「Cannot assign to property: 'self' is immutable」上点了 Xcode 的修复建议 **「Mark method … as 'mutating'」**（或让其他工具改的）。这条路是死胡同——SwiftUI View 的 struct 里，`mutating` 方法无法从按钮闭包 / 非 mutating 方法里调用，只会把错误从方法内部转移到调用点。正确修法（已内置在交付文件里）是给持久化属性加 `nonmutating set`。

---

## 二、操作三步（彻底清零）

### 第 1 步：全量替换（推荐删掉旧文件夹，重新解压本 zip）

混搭文件夹不可救药，最稳妥：

```
1. 删除（或移走）现有 pivotpath-v3.14.1-full-mac 整个文件夹
2. 解压 pivotpath-v4.2.0-hotfix2-full-mac.zip
3. 打开其中的 ios/PivotPath.xcodeproj
```

若想保留现有文件夹：把 zip **解压覆盖**到同一上级目录（264 个文件全部覆盖，选「替换」），或手动把 `hotfix2-单文件替换包` 里的 `ios/`、`onekey/` 两个目录整体拖到项目根目录选「替换」。

### 第 2 步：清理 Xcode 缓存（陈旧错误清单会残留）

- 菜单 **Product → Clean Build Folder**（⇧⌘K）
- 若错误清单仍显示已修复行的旧错误：删除 `~/Library/Developer/Xcode/DerivedData/` 下名为 `PivotPath-…` 的文件夹后重开工程

### 第 3 步：三个搜索自检（Xcode 里 ⌘F）

| 文件 | 搜索串 | 预期 |
|---|---|---|
| RoundtableLiveView.swift | `nonmutating set {` | 命中 1 处（约 67 行） |
| RoundtableLiveView.swift | `mutating func` | **0 命中**（有命中=还是被手改的版本） |
| RoundtableKit.swift | `PP.font(13).italic()` | 命中 1 处（336 行） |
| RoundtableMinutesSection.swift | `submit(op, "accepted"` | 命中 4 处（491/505/612/920 行附近） |
| RoundtableMinutesSection.swift | `submit(op, "deferred"` | 命中 3 处；`submit(op, "edited"` 命中 1 处 |

四项全对，再编译即应通过。

---

## 三、铁律：不要点 Xcode 的「Mark as mutating」

本项目 View 层的正确修复模式是 `nonmutating set`（与 @AppStorage 同款机制），已内置在交付文件中。任何「Mark method as 'mutating'」的修复建议都只会把错误挪个位置。

若全量替换 + Clean Build 后仍有新报错，把完整错误清单发回（附文件路径与行号），按行修复——iOS 端此前从未过真编译器（沙箱无 Xcode，此前只有静态体检），首轮暴露的 8 处已修，理论上已清零（全树审计：`mutating func` 0 处 / `PP.font` 字重全合法 / 计算属性无非法赋值）。

---

## 四、hotfix1 修复内容回顾（代码不变，随包携带）

1. RoundtableKit.swift:336 — `PP.font(13, .italic)` → `PP.font(13).italic()`（`.italic` 是字形变体不是 `Font.Weight`）
2. RoundtableLiveView.swift:67 — 游标持久化 setter 加 `nonmutating`（修复 470/595 两处「self is immutable」）
3. RoundtableMinutesSection.swift — `submit` 的 status 形参是 String（服务端契约五值 accepted/edited/rejected/deferred/converted），8 处 `.accepted/.deferred/.edited` 枚举简写改字符串字面量 + 签名 `edited: String? = nil` 补默认值
4. onekey/scripts/walkthrough-screening.sh — `$JD1（` 加花括号 `${JD1}（`（bash UTF-8 边界健壮化）

服务端 / onekey / 契约零改动，G1-G7 验收口径不受影响；swift_lint 41 Swift + 27 shell 全绿。
