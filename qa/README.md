# QA / 契约测试（v6.2）

| 产物 | 用途 | 运行方式 |
|---|---|---|
| `contract_test.sh` | 学生端 + 学校 Console + Admin 2.0 + Growth OS + 支付层全链路契约（104 条断言，含迁移重启幂等） | `bash qa/contract_test.sh` |
| `maestro/student_onboarding.yaml` | Maestro 动线 1：清空状态 → 迁移浮层 → 两卡 → onboarding 4 步 → 学生 Home | `maestro --device <UDID> test qa/maestro/student_onboarding.yaml` |
| `maestro/student_direction.yaml` | Maestro 动线 2：onboarding → 找方向 → 方向页（专业预设/本校样本兜底）→ 选方向 → 学期路径 → 加入计划 | 同上 |
| `maestro/student_resume.yaml` | Maestro 动线 3：onboarding → 简历 Tab → 保存教育 → 课程建议（确认后应用）→ Activities → 导出 | 同上 |
| `maestro/student_apply.yaml` | Maestro 动线 4：onboarding → 投递板 → 新增岗位 → 改状态为「已投」→ 自动补投递时间 | 同上 |
| `maestro/student_upgrade.yaml` | Maestro 动线 5：onboarding → 升级页 → 选季卡 → 报价 → mock 开通 → 权益生效 | 同上 |
| `maestro/student_interview.yaml` | Maestro 动线 6：onboarding → 方向 → brag → 简历 → 主 CTA「练一场」→ 面试阵容 | 同上 |
| `maestro/student_record.yaml` | Maestro 动线 7：我的 → Career Record → 生成分享卡 → 推荐码 | 同上 |
| `maestro/student_orgcode.yaml` | Maestro 动线 8：升级页 → 社团/校园 code(DATACLUB30) → 兑换 → Pro 生效 | 同上 |
| `playwright/console.spec.ts` | 学校 Console 三屏 + Admin 配置中心（跨租户 403、样本<10、学生表无邮箱） | 见下 |
| `screenshots.sh` | Console/Admin 页面截图（headless Chrome） | `BASE_URL=... ADMIN_TOKEN=... bash qa/screenshots.sh` |

## Maestro 环境（本机已验证）

```bash
export JAVA_HOME=/opt/homebrew/opt/openjdk@17/libexec/openjdk.jdk/Contents/Home
export PATH="$HOME/.maestro/bin:$JAVA_HOME/bin:$PATH"
maestro --version          # 2.12.1
xcrun simctl list devices | grep Booted
maestro --device <UDID> test qa/maestro/student_onboarding.yaml
```

**模拟器选择**：必须用带中文字体的 runtime。本机 `iPhone 17 (iOS 27.2)` 正常；`iPhone 17 Pro (iOS 26.3)` 的 SpringBoard/App 中文会显示成方框（缺 CJK 字体），会导致中文选择器匹配失败。

**服务端**：`ipp6 -config onekey/config -data <dir> -addr 0.0.0.0:18080`
（App 默认连 `http://192.168.1.42:18080`；只绑 127.0.0.1 时真机/模拟器默认地址连不上）。

**每条动线各自串了 onboarding**（`runFlow: file: student_onboarding.yaml`），从干净账号出发，可独立重复执行；
每条约 2.5–3.5 分钟。截图输出在 `--test-output-dir` 的 `*/takeScreenshot/`。

## 2026-11-10 实跑结果

| Flow | 结果 |
|---|---|
| student_onboarding | ✅ PASS（EXIT=0） |
| student_direction | ✅ PASS（EXIT=0） |
| student_resume | ✅ PASS（EXIT=0） |

实跑抓到并修复的真 bug：
1. **年份选择显示「2,027」**：`Button("\(y)")` 走 LocalizedStringKey → 数字被分组格式化；改 `Button(String(y))`。
2. **onboarding 完成后 Home 仍显示「先补一份学生资料」**：模式门关闭后未刷新 AppState 档案，Home 的 `.task` 也已跑过；`StudentEntryView.finish()` 补 `loadStudentProfile()` + Home `.onChange(of: studentProfile)` 重载。
3. **简历 Tab 预加载导致 onboarding 后教育/课程建议不刷新**：同一个 `.onChange` 修复。


## Playwright（本机实跑通过）

```bash
cd qa/playwright && npm i                 # @playwright/test
# 用本机 Chrome，不下载浏览器（playwright.config.ts 已配 channel: 'chrome'）
BASE_URL=http://127.0.0.1:18080 ADMIN_TOKEN=$(cat <data>/admin-token.txt) npx playwright test
```
实测：**1 passed**。覆盖：登录 → 概览（DEMO DATA）→ 小样本 `sample < 10` → 学生表无邮箱/无原文 →
报表（指标字典/PDF 下载，断言「已渲染」因为藏在隐藏 tab）→ 跨租户 403 → Admin 登录 → 配置中心 h1/发布单。
