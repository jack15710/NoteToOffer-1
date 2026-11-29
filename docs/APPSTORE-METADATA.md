# App Store 商品页文案与合规答案（v1.0）

> 主语言 en-US；以下英文为填写值，中文仅备注。

## 1. 标题与副标题

- **Name (30)**: `NoteToOffer: Resume Tailor`
- **Subtitle (30)**: `ATS resume review & rewrite`

备选标题：`NoteToOffer – ATS Resume`（24）

## 2. 关键词（100 字符，逗号分隔，不要空格）

```
resume,ats,cv,job,interview,career,review,rewrite,student,internship,apply,offer,hiring
```

## 3. 推广文本（170 字符，可随时更新）

```
Paste a job description, get an ATS-ready resume in minutes. Review like a hiring panel, rewrite what matters, export clean PDF or DOCX.
```

## 4. 描述（4000 字符以内）

```
NoteToOffer turns your resume into one that survives the screening stage.

Most rejections happen before a human ever reads your resume. NoteToOffer reviews your resume the way a hiring panel would, then rewrites it for the specific role you are targeting.

WHAT YOU GET

• Five-perspective review — screening, HR, first-round interviewer, hiring manager, and executive lenses, consolidated into one prioritized list.
• Concrete edits, not advice — every finding comes with the exact replacement text you can apply.
• Keyword alignment — we map the job description to your real evidence and show exactly which terms are missing, which are weak, and which you should not claim.
• One-click rewrite — apply the edits you accept and generate a clean, single-column, ATS-parseable resume.
• Template gallery — switch layout at any time; the content stays ATS-safe.
• Quick align — paste a JD and align your resume to it in about a minute.
• Interview prep — the questions your resume invites, and how to answer them.

BUILT FOR BOTH PATHS

Students and recent graduates get an entry-level track that treats coursework, projects, competitions and part-time work as first-class evidence.
Professionals get a mid-to-senior track calibrated to the seniority in the target posting.

PRIVACY

Your resume is yours. We do not sell data and we do not use your resume to train third-party models. You can delete your account and data from inside the app at any time.

NoteToOffer is a resume preparation tool. It does not guarantee interviews or offers, and it never invents credentials, employers, dates or awards. Accuracy of the final resume is the user's responsibility.
```

## 5. URL 字段

- **Support URL**: `https://notetooffer-legal.pages.dev/support`（需真实存在；否则临时用 `https://www.notetooffer.com`）
- **Marketing URL**（可选）: `https://www.notetooffer.com`
- **Privacy Policy URL**: `https://notetooffer-legal.pages.dev/privacy`（**必填，提审前必须可访问**）

## 6. 版权

`2026 NoteToOffer`

## 7. App 隐私（App Privacy）填写答案

**是否用于追踪（Tracking）**：No
（未集成广告 SDK、未跨 App 追踪）

**收集的数据类型**

| 类别 | 具体项 | 是否关联身份 | 用途 |
|---|---|---|---|
| Contact Info | Email address | 是 | App 功能（账号）、账号管理 |
| **User Content** | 简历、JD、随手记（Brag）、面试回答、发帖截图 | 是 | App 功能（评审/生成/面试/推广） |
| Identifiers | Device ID | 是 | App 功能（免注册设备账号、防滥用） |
| Usage Data | 产品交互事件 | 是 | Analytics（改进产品） |
| Purchases | 订阅状态 | 是 | App 功能（权益） |

**用途勾选**：App Functionality、Analytics
**不勾选**：Advertising、Tracking、Third-Party Advertising

> 技术说明：简历/随手记/面试文本发送到模型服务商（数据处理方），不出售、不用于训练。当前语音为端侧识别，不上传音频，因此不申报 Audio Data；若未来改为服务端识别，需同时更新隐私政策与 App Privacy。

## 8. 截图（必须）

| 设备 | 尺寸 |
|---|---|
| 6.9"（iPhone 16 Pro Max） | 1320 × 2868 |
| 6.5"（iPhone 11 Pro Max / XS Max） | 1242 × 2688 |

建议 5 张：① 评审结果总览 ② 逐条改写建议 ③ 关键词缺口 ④ 模板预览 ⑤ 导出成功。

## 9. 审核备注（App Review Information）

- 无需登录即可体验：App 使用设备账号，首次启动会要求选择模式。
- 若需测试账号：留空（设备账号自动创建）。
- 备注：`No login required; a device-based account is created on first launch. Resume review requires the user to paste resume text.`

## 10. 提审前检查

- [ ] 隐私政策 URL 可访问
- [ ] 支持 URL 可访问
- [ ] 截图 6.9" + 6.5" 齐备
- [ ] App 隐私已填并发布
- [ ] 年龄分级问卷完成（建议 4+）
- [ ] 出口合规已声明（Info.plist 已含 ITSAppUsesNonExemptEncryption=false）
- [ ] 构建已上传且处理完成
