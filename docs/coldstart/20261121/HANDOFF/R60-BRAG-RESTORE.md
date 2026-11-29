# r60 Brag digest 恢复 + 工具退役边界修正

## 为什么错
r59 把 `V71ToolsView` 里所有卡都当成“工具”，其中包含 Brag digest。  
但 Brag digest 不是 Variant/Direction 那种可选工具，它是 **Brag 并入简历的核心链路**：

```
30 条 brag → BRAG_DIGEST_EN/ZH（一次 LLM，扣 organize）
→ digest overall + 30 note summaries
→ 检索 top5 digest
→ 用户选 note（≤15）
→ createMergeSession
→ ReviewFlow P1 → P2
```
下线 digest 会让“Brag 并入简历”没有入口、没有摘要层，只剩旧 BRAG_ORGANIZE（legacy）/S34（已退役）。

## 已修正
1. `BRAG_DIGEST_EN/ZH` 从 `toolPromptSlots` 移除，恢复 **Active**；
   - Prompt 页当前：Active 运行时 7 · Active 配置 23 · 工具槽位（退役）6 · 其他退役 31。
2. 工具槽位只保留真正的工具：
   - `ALIGN_JD_EN/ZH`
   - `ALIGN_LIGHT_EN/ZH`
   - `DIRECTION_EXPLORE`
   - `BRAG_ORGANIZE_EN`（旧整理接口，legacy）
3. `ResumeHubView` 的 v7.1 tools 入口保持移除（Variant/Direction/Resume check/Growth Ledger 暂退役）。
4. 在 **Brag 随手记页（CaptureTabView）** 增加 `Merge Brag into resume` 入口：
   - 不依赖已下线的 tools；
   - 进入 `BragDigestView` → 30 条 digest → 选 note → merge → 评审。
5. 后台 Prompt 页 “工具槽位（已退役，6）” 单独折叠；Brag digest 在 Active（中文/English 分别显示）。

## 验证
- 页面实测：`BRAG_DIGEST_ZH active config active 中文`，分类为成长账本批量摘要；
- 工具组 6 个，不含 digest；
- 后端 `go test ./...` EXIT=0；iOS BUILD SUCCEEDED。

## 包
```
包：work/PivotPath-v7.1-core-20261121-r60.zip
SHA256：见 .sha256
未部署、未 push
```
