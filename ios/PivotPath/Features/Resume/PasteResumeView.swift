// PasteResumeView.swift — 【r43b 起：旧版圆桌入口，只读保留，不再作为新评审入口】
//
// 新入口统一为 ReviewFlowV71View（贴入即解析 → P1 → 圆桌 → 报告 → 确认 → 生成）。
// 本页仍保留：历史 deepdig 单的续看/只读路径（RoundtableLiveView）与旧数据可读；
// 所有 ResumeHub / InterviewTab / GrowthArchive / OnePlusOne 的入口已在 r43b 切到新动线。
//
// 原注释：深挖入口（index-4 屏 1）：简历输入（粘贴/文件双 tab）+ JD 槽（可选）+ 意向。
//
// v3.9.16 交互精简（用户需求原话）：
//   「去掉头上的两个大的选择按钮‘只挖简历’‘简历+JD’；输入部分采用简历+JD 页面，
//    JD 输入框标注清楚（可选）」
//   ——模式双选卡删除，JD 槽恒显且标（可选）；模式由内容自动判定：
//     JD ≥50 字（服务端 jd_min_chars）→ jd_resume；否则 → resume_only（不阻塞、不丢输入）。
//   键盘修复：点任意非编辑区域自动收起（scrollDismissesKeyboard + onTapGesture + 键盘收起条）。
// v3.9.15 简历即时落库：粘贴/文件解析任一途径改变内容即防抖 600ms 自动 POST /api/resume/draft
//   （指纹 SHA-256 前 16）；进入页面自动拉草稿预填（跨设备/重装/换天进来都不丢）。
// v3.9.15 文件上传：粘贴旁「上传文件」tab——
//   PDF → PDFKit 端侧提文本；TXT/MD → 直读；DOCX → 服务端 /api/resume/parse 解析；
//   扫描件（无文字层）解析文本过短 → 明确提示转粘贴，不硬塞。
// v3.11.0 PRD v1.5：
//   FR-C 断点续看预填——进页拉 /api/deepdig/state，本地无输入（resume/jd 皆空）才带入上次输入，
//   不覆盖已输入内容；页头提示行 + 一键清空。start 响应 already_running 时静默续看（不扣额不重建）。
//   FR-D 重投一致提示——本地归一化 hash（去空白 + 全角转半角，SHA-256 前 12 位，与服务端同源）
//   比对 /api/resume/history，命中时提示「评分口径将沿用历史版本」。
import SwiftUI
import UniformTypeIdentifiers
import PDFKit
import CryptoKit

struct PasteResumeView: View {
    @Environment(\.showPaywall) var showPaywall
    @EnvironmentObject var app: AppState

    @State private var resume = ""
    @State private var jd = ""
    @State private var intent = ""
    @State private var busy = false
    @State private var error: APIError?
    @State private var showFailAlert = false   // v3.9.12：失败必弹 alert（横幅易被滚动裁掉）
    @State private var goDig = false
    @State private var goResumeDig = false // v3.14.1 FR-D5：进行中单直达续看（prefillFromState 驱动）

    // v3.9.15 输入方式（粘贴 | 上传文件）
    @State private var inputTab = 0
    @State private var showFileImporter = false
    @State private var parsing = false
    @State private var parseNote: String?

    // v3.9.15 草稿即时落库状态
    @State private var draftSaveTask: Task<Void, Never>?
    @State private var draftSavedFp: String?
    @State private var draftSavedAt: String?

    // v3.11.0 PRD v1.5 FR-C：预填提示行（nil = 不显示；文案已含日期）
    @State private var prefillNote: String?
    // v3.11.0 PRD v1.5 FR-D：重投一致提示（text_hash → 日期；命中才显示提示）
    @State private var historyHashes: [String: String] = [:]
    @State private var resumeMatchDate: String?

    // v4.0 圆桌（§6.1）：hero 座位角色卡 sheet + coach mark + 开播前确认卡
    @State private var showRoleIntro = false
    @State private var introRoles: [RTRoleIntroBox.RTRoleCard] = []
    @State private var showCoachMark = true
    @AppStorage("rt_confirm_seen_digs") private var confirmSeenDigs: String = ""   // 同一 dig 只弹一次
    @State private var showConfirmCard = false
    @State private var confirmBusy = false
    // v4.2 D13 E1：投递预演快捷条（hero 区下方通栏细条 → ScreeningEntryView）
    @State private var goScreening = false
    // v4.5 P-12（P0-02）：旁路按钮——先不挖，直接记一笔 → 随记录音页
    @State private var showBypassCapture = false

    /// v3.9.16：服务端 jd_min_chars=50——JD 贴够 50 字自动走「简历+JD」双火，不足按通用模式挖
    private let jdMinChars = 50

    /// v3.9.16：模式由内容自动判定（不再手选）
    private var mode: String {
        jd.trimmingCharacters(in: .whitespacesAndNewlines).count >= jdMinChars ? "jd_resume" : "resume_only"
    }

    private let sample = L10n("He Qiang · Regional Sales Director · 10 years\n- Led a 32-person sales team with annual revenue of 120 million, and the renewal rate is 12 points higher than the industry average\n- Established a large customer grading system, and the contribution proportion of TOP20 customers increased from 41% to 63%\n- Promoted the implementation of CRM, and increased human efficiency by 28%")

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let error { PPErrorBanner(error: error) }

                // v4.5 P-12：首屏衔接句 + 信任行（旁路入口的前置铺垫——逐字）
                VStack(alignment: .leading, spacing: 4) {
                    Text(L10n("Tell the interview team about your experience and they can help you write the first resume that will pass the screening process."))
                        .font(PP.font(14)).foregroundColor(PP.textMid)
                    Text(L10n("Everything you say can always be exported and deleted."))
                        .font(PP.font(11)).foregroundColor(PP.textLow)
                }
                .frame(maxWidth: .infinity, alignment: .leading)

                // v4.0 第一幕 · 空桌 hero（§6.1：静态圆桌 + 主副标 + 座位可点）
                heroSection

                // v4.2 D13 E1：投递预演快捷条（hero 下方通栏细条——视觉权重明显低于 hero；
                // 出现条件：设备上存在已完成圆桌的简历（digState reported）且特性可用（/screening/resumes
                // 非 404，结果缓存在 AppState 进页拉一次）；新用户首屏保持纯空桌叙事）
                if screeningStripVisible {
                    screeningStrip
                }

                // v3.11.0 PRD v1.5 FR-C：预填提示行（输入区上方；带入上次输入的可见性 + 一键清空）
                if let prefillNote { prefillNoteRow(prefillNote) }

                resumeEditor
                jdSlot
                intentBox
                startButton
                // v4.5 P-12（P0-02）：旁路按钮——先不挖，直接记一笔（次级样式，主 CTA 下方）
                Button {
                    showBypassCapture = true
                } label: {
                    Text(L10n("Don’t dig it out yet, just write it down."))
                        .font(PP.font(13)).foregroundColor(PP.accentText)
                        .frame(maxWidth: .infinity)
                        .frame(minHeight: 44)
                }
                .buttonStyle(.plain)
                privacyNote
            originalInputNote
            }
            .padding(16)
        }
        // v3.9.16 键盘三重收起：滚动即收（下拉跟随）+ 点任意非编辑区域收 + 键盘上沿「收起」条
        .scrollDismissesKeyboard(.interactively)
        .ppDismissKeyboardOnTap()
        .ppKeyboardDismissBar()
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Roundtable review"))   // v4.2 F13.1：管线名一律「圆桌评审」（原「简历深挖」退役——UI 标题零「深挖」）
        .navigationDestination(isPresented: $goDig) { RoundtableLiveView(mode: mode) }
        // v3.14.1 FR-D5：入口收敛——进行中单直达续看（与成长页进行中卡同动线；见 prefillFromState）
        .navigationDestination(isPresented: $goResumeDig) {
            RoundtableLiveView(mode: app.digState?.mode ?? "resume_only", resumeDig: true)
        }
        // v4.2 D13 E1：快捷条 → 投递预演入口页（nil 预绑定 = 打开选择器）
        .navigationDestination(isPresented: $goScreening) {
            ScreeningEntryView(prebound: nil, entry: "home_strip")
        }
        // v3.9.12：开播失败强制弹窗——任何错误用户必须看得见（不再静默/屏幕外）
        // v4.2 F13.1：术语语境统一（「开挖」→圆桌开播语境）
        .alert(L10n("The roundtable failed to start broadcasting"), isPresented: $showFailAlert) {
            Button(L10n("Got it"), role: .cancel) {}
        } message: {
            Text(error?.message ?? L10n("Unknown error, please try again"))
        }
        // v3.9.15：进来先拉草稿——任何时候回来都能直接续上
        // v3.11.0 PRD v1.5：FR-C 深挖状态预填（本地无输入才带入）+ FR-D 历史 hash 比对表
        .task {
            await loadDraft()
            await prefillFromState()
            await probeScreening()   // v4.2 D13 E1：快捷条可用性探测（结果缓存 AppState，一次拉取）
            await loadHistoryHashes()
        }
        .onDisappear { draftSaveTask?.cancel() }
        .fileImporter(isPresented: $showFileImporter,
                      allowedContentTypes: [.pdf, .plainText, .text, .utf8PlainText, .ppDocx],
                      allowsMultipleSelection: false) { result in
            handleFilePick(result)
        }
        // v4.0 §6.1-5：开播前确认卡（同一 dig 只弹一次；v4.2 F6.1 加时长预告行→加高）
        .sheet(isPresented: $showConfirmCard) {
            confirmSheet
                .environmentObject(app)
                .presentationDetents([.height(450)])
        }
        // v4.5 P-12（P0-02）：旁路 → 随记录音页（关 sheet 后回本页继续可填简历）
        .sheet(isPresented: $showBypassCapture) {
            CaptureRecorderView(entry: "paste_bypass")
                .environmentObject(app)
        }
    }

    // MARK: 简历输入（v3.9.15：粘贴 | 上传文件 双 tab）

    private var resumeEditor: some View {
        VStack(alignment: .leading, spacing: 8) {
            Picker(L10n("Input method"), selection: $inputTab) {
                Text(L10n("Paste text")).tag(0)
                Text(L10n("Upload files")).tag(1)
            }
            .pickerStyle(.segmented)

            if inputTab == 0 {
                pasteArea
            } else {
                uploadArea
            }

            // v3.9.15 草稿状态行：已自动保存 + 指纹（信任感——内容在后端，进来就能导回）
            draftStatusRow

            Text(L10n("{0} words · ≥80 words to start broadcasting · upper limit 3000 (automatic truncation when exceeded)", resume.count))
                .font(PP.font(11))
                .foregroundColor(resume.count >= 3000 ? PP.red : (resume.count >= 80 ? PP.green : PP.textLow))
            // v3.11.0 PRD v1.5 FR-D：重投一致提示（字数行下方；命中历史版本 hash 才显示）
            if let resumeMatchDate {
                Label(L10n("Consistent with {0} roundtable input · The scoring criteria will follow the historical version", resumeMatchDate), systemImage: "arrow.triangle.2.circlepath")
                    .font(PP.font(11)).foregroundColor(PP.accentText)
            }
        }
        .modifier(PP.cardBG())
    }

    private var pasteArea: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(L10n("Paste resume")).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                Spacer()
                Button(L10n("Example")) { resume = sample }
                    .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
            }
            TextEditor(text: $resume).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                .font(PP.font(14))
                .frame(minHeight: 150)
                .scrollContentBackground(.hidden)
                .onChange(of: resume) { _, v in
                    if v.count > 3000 { resume = String(v.prefix(3000)) } // v3.9.5：与服务端 input_limits 同步
                    scheduleDraftSave()
                    updateHistoryMatch(v) // v3.11.0 PRD v1.5 FR-D：重投一致提示（纯 @State 比对，不触发保存）
                }
                .overlay(alignment: .topLeading) {
                    if resume.isEmpty {
                        Text(L10n("Paste the entire paragraph - keep your experience, numbers, and responsibilities. Don't delete it to \"such and such company, such and such position.\" Don’t have a ready-made resume? Just jot down a few lines about your experience and paste it on the homepage, and the panel will start working as usual."))
                            .font(PP.font(13)).foregroundColor(PP.textLow).padding(14).allowsHitTesting(false)
                    }
                }
                .padding(8)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 13)))
        }
    }

    private var uploadArea: some View {
        VStack(alignment: .leading, spacing: 10) {
            Button {
                showFileImporter = true
            } label: {
                VStack(spacing: 8) {
                    if parsing {
                        ProgressView().tint(PP.accentText)
                        Text(L10n("Parsing…")).font(PP.font(12)).foregroundColor(PP.textMid)
                    } else {
                        Image(systemName: "square.and.arrow.down.on.square")
                            .font(.system(size: 26)).foregroundColor(PP.accentText)
                        Text(L10n("Select resume file")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                        Text(L10n("PDF / Word (docx) / TXT · Automatically save the draft after parsing and edit it again"))
                            .font(PP.font(11)).foregroundColor(PP.textMid)
                    }
                }
                .frame(maxWidth: .infinity)
                .frame(minHeight: 130)
                .background(PP.accentSoft.opacity(0.5).clipShape(RoundedRectangle(cornerRadius: 13)))
                .overlay(RoundedRectangle(cornerRadius: 13).stroke(PP.accent.opacity(0.4), style: StrokeStyle(lineWidth: 1.2, dash: [5])).opacity(parsing ? 0 : 1))
            }
            .buttonStyle(.plain)
            .disabled(parsing)

            if let note = parseNote {
                Label(note, systemImage: note.hasPrefix("已导入") ? "checkmark.circle.fill" : "exclamationmark.triangle.fill")
                    .font(PP.font(11))
                    .foregroundColor(note.hasPrefix("已导入") ? PP.green : PP.yellow)
            }

            if !resume.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    Text(L10n("Parsed content (editable)")).font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
                    Text(resume.prefix(400) + (resume.count > 400 ? "…" : ""))
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                        .lineLimit(6)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(10)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
                }
            }
        }
    }

    private var draftStatusRow: some View {
        HStack(spacing: 6) {
            Image(systemName: "checkmark.shield.fill")
                .font(PP.font(10)).foregroundColor(PP.green)
            if let fp = draftSavedFp {
                Text(L10n("Automatically saved to your account · Fingerprint {0}{1}", String(fp.prefix(8)), draftSavedAt != nil ? "" : ""))
                    .font(PP.font(10)).foregroundColor(PP.textLow)
            } else if resume.count >= 10 {
                Text(L10n("Saving automatically...")).font(PP.font(10)).foregroundColor(PP.textLow)
            } else {
                Text(L10n("Enter ≥10 words and the draft will be automatically saved - import it directly after changing the day/reinstalling/changing the machine.")).font(PP.font(10)).foregroundColor(PP.textLow)
            }
            Spacer()
        }
    }

    // v3.9.16：JD 槽恒显且标注（可选）——不再藏在模式切换后面
    private var jdSlot: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(L10n("JD original text (optional)")).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                Spacer()
                Text(L10n("{0}/300 (automatic truncation exceeded)", jd.count))
                    .font(PP.font(10)).foregroundColor(jd.count >= 300 ? PP.red : PP.textLow)
            }
            TextEditor(text: $jd).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                .font(PP.font(14))
                .frame(minHeight: 100)
                .scrollContentBackground(.hidden)
                .onChange(of: jd) { _, v in
                    if v.count > 300 { jd = String(v.prefix(300)) } // v3.9.5：与服务端 input_limits 同步
                }
                .overlay(alignment: .topLeading) {
                    if jd.isEmpty {
                        Text(L10n("Please import/paste jd (doc/pdf format supported · Optional - do not paste JD, generally optimized according to position direction)"))
                            .font(PP.font(13)).foregroundColor(PP.textLow).padding(14).allowsHitTesting(false)
                    }
                }
                .padding(8)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 13)))
            // v3.9.16：JD 不足 50 字不参与解码——明确告知，不静默丢弃也不阻塞
            if !jd.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
                jd.trimmingCharacters(in: .whitespacesAndNewlines).count < jdMinChars {
                Label(L10n("JD requires ≥{0} characters to participate in decoding questions (currently only resumes will be evaluated)", jdMinChars), systemImage: "info.circle.fill")
                    .font(PP.font(10)).foregroundColor(PP.yellow)
            } else if jd.trimmingCharacters(in: .whitespacesAndNewlines).count >= jdMinChars {
                Label(L10n("Recognized JD (≥{0} words) - the roundtable will evaluate it against the JD (decoding requirements + key questions)", jdMinChars), systemImage: "checkmark.circle.fill")
                    .font(PP.font(10)).foregroundColor(PP.green)
            }
        }
        .modifier(PP.cardBG())
    }

    private var intentBox: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(L10n("Directional intention (optional)")).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
            TextField(L10n("e.g. moving from sales to solutions / customer success"), text: $intent, axis: .vertical)
                .font(PP.font(14))
                .lineLimit(1...3)
                .onChange(of: intent) { _, v in
                    if v.count > 200 { intent = String(v.prefix(200)) } // v3.9.5：与服务端 input_limits 同步
                }
                .padding(11)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
        }
        .modifier(PP.cardBG())
    }

    private var startButton: some View {
        Button {
            Task { await start() }
        } label: {
            // v3.9.16：JD 可选——不再因 JD 长度禁用开挖
            // v3.14.0 A6：深挖动作命名统一（开挖·两把火 退役）
            // v4.0 §6.1-4：CTA 主按钮文案改「把简历放上评审桌」
            PPPrimaryButton(title: mode == "jd_resume" ? L10n("Put your resume on the review table (JD identified)") : L10n("Put your resume on the review table"), loading: busy)
        }
        .disabled(busy || resume.count < 80)
        .buttonStyle(.plain)
    }

    /// v3.14.0 A3：原始输入标识（简历原文唯一展示 = 版本史「你的原稿」行；本页只是编辑态）
    private var originalInputNote: some View {
        Label(L10n("This input is the original resume text (version history \"your original\" line); the changes started with the release of the roundtable minutes"), systemImage: "doc.text")
            .font(PP.font(11)).foregroundColor(PP.textLow)
    }

    private var privacyNote: some View {
        Label(L10n("Your resume will only be used for your roundtable review and question generation, and will never appear in the question bank (contract red line F4)"), systemImage: "lock.shield.fill")
            .font(PP.font(11)).foregroundColor(PP.textLow)
            .frame(maxWidth: .infinity)
    }

    // MARK: v3.11.0 PRD v1.5 FR-C：预填提示行（页头 · 输入区上方）

    private func prefillNoteRow(_ note: String) -> some View {
        HStack(spacing: 8) {
            Image(systemName: "arrow.uturn.backward.circle.fill")
                .font(PP.font(10)).foregroundColor(PP.accentText)
            Text(note)
                .font(PP.font(11)).foregroundColor(PP.textMid)
            Spacer()
            // 清空：恢复空白输入态并隐藏提示（空文本不过 ≥10 字门禁，不触发草稿保存）
            Button {
                resume = ""
                jd = ""
                intent = ""
                prefillNote = nil
            } label: {
                PPBadge(text: L10n("Clear"), tint: PP.accentText)
            }
            .buttonStyle(.plain)
        }
        .padding(10)
        .background(PP.accentSoft.opacity(0.5).clipShape(RoundedRectangle(cornerRadius: 11)))
    }

    // MARK: 草稿即时落库（v3.9.15）

    /// 进来先拉草稿预填（账号下唯一活跃草稿；本地已有内容则不覆盖——正在编辑的优先）
    private func loadDraft() async {
        let r: APIResult<ResumeDraftBox> = await app.api.request("GET", "/api/resume/draft")
        if case .ok(let box) = r {
            app.resumeDraftChars = box.text.count // v3.9.16：回写首页门禁状态
            if !box.text.isEmpty, resume.isEmpty {
                resume = box.text
                draftSavedFp = box.fingerprint
                draftSavedAt = box.updated_at
            }
        }
    }

    /// 防抖 600ms 自动保存（≥10 字；服务端生成指纹回填状态行）
    private func scheduleDraftSave() {
        draftSaveTask?.cancel()
        let text = resume
        guard text.count >= 10 else { return }
        draftSaveTask = Task {
            try? await Task.sleep(nanoseconds: 600_000_000)
            guard !Task.isCancelled else { return }
            let r: APIResult<ResumeDraftBox> = await app.api.request("POST", "/api/resume/draft", body: ["text": text])
            if case .ok(let box) = r {
                draftSavedFp = box.fingerprint
                draftSavedAt = box.updated_at
                app.resumeDraftChars = text.count // v3.9.16：回写首页门禁状态（存够 80 字面试门即解锁）
            }
        }
    }

    // MARK: v3.11.0 PRD v1.5 FR-C：断点续看预填（GET /api/deepdig/state）

    /// v3.14.1 FR-D5：深挖入口收敛——本页是全 App 深挖入口唯一宿主（成长/方向/简历/面试 4 处入口
    /// 均 push 本页）。进行中单（digging/fire1_done）存在时不再留在输入页让用户重新粘贴
    /// （点开挖也是 already_running 复用同一单），直接自动续接续看页——一处收敛，全入口生效。
    /// 无进行中单：原有预填逻辑不变（本地无输入才带入上次输入，绝不覆盖已输入内容）。
    private func prefillFromState() async {
        let r: APIResult<DigStateBox> = await app.api.request("GET", "/api/deepdig/state")
        guard case .ok(let box) = r else { return }
        app.digState = box   // v4.2 D13：全态同步（E1 快捷条 reported 判定同源——running 分支原有赋值不变）
        // FR-D5：进行中单 → 直达续看（resumeDig=true：不 POST start、跳过本地过场直接轮询）
        if box.isRunning {
            goResumeDig = true
            return
        }
        guard let inputs = box.inputs else { return }
        guard resume.isEmpty && jd.isEmpty else { return } // 草稿回填/手输优先
        if let rt = inputs.resume_text { resume = rt }
        if let jt = inputs.jd_text { jd = jt }
        if let it = inputs.intent { intent = it }
        // 有实际带入内容才显示页头提示行（日期取 created_at 前 10 位）
        if !resume.isEmpty || !jd.isEmpty || !intent.isEmpty {
            prefillNote = L10n("Last input has been brought in") + (box.created_at.map { " · \(String($0.prefix(10)))" } ?? "")
        }
    }

    // MARK: v3.11.0 PRD v1.5 FR-D：重投一致提示（本地 hash 比对 /api/resume/history）

    /// 拉历史版本 hash 表（text_hash → 日期）；拉到后对当前输入补一次比对
    /// （预填/草稿回填先于本请求完成时 onChange 已错过——此处兜底）
    private func loadHistoryHashes() async {
        let r: APIResult<ResumeHistoryBox> = await app.api.request("GET", "/api/resume/history")
        guard case .ok(let box) = r else { return }
        var map: [String: String] = [:]
        for v in box.versions {
            if let h = v.text_hash, !h.isEmpty {
                map[h] = String(v.created_at.prefix(10))
            }
        }
        historyHashes = map
        updateHistoryMatch(resume)
    }

    /// resume 变化即比对：命中历史 hash → 显示「与 {日期} 深挖输入一致」；不命中/清空 → 隐藏
    private func updateHistoryMatch(_ text: String) {
        guard !historyHashes.isEmpty, !text.isEmpty else {
            resumeMatchDate = nil
            return
        }
        resumeMatchDate = historyHashes[normalizedHash(text)]
    }

    /// 与服务端同源的归一化 hash：去所有空白字符（.whitespacesAndNewlines；U+3000 全角空格按空白处理）
    /// + 全角转半角（0xFF01-0xFF5E 减 0xFEE0），SHA-256 十六进制小写取前 12 位
    private func normalizedHash(_ text: String) -> String {
        var view = String.UnicodeScalarView()
        for scalar in text.unicodeScalars {
            if scalar.value == 0x3000 || CharacterSet.whitespacesAndNewlines.contains(scalar) { continue }
            if (0xFF01...0xFF5E).contains(scalar.value), let half = UnicodeScalar(scalar.value - 0xFEE0) {
                view.append(half)
            } else {
                view.append(scalar)
            }
        }
        let digest = SHA256.hash(data: Data(String(view).utf8))
        return digest.map { String(format: "%02x", $0) }.prefix(12).joined()
    }

    // MARK: 文件上传（v3.9.15）

    private func handleFilePick(_ result: Result<[URL], Error>) {
        guard case .success(let urls) = result, let url = urls.first else { return }
        parsing = true
        parseNote = nil
        let ext = url.pathExtension.lowercased()
        Task {
            defer { parsing = false }
            // 安全作用域访问（iCloud/文件 App 选取的文件）
            guard url.startAccessingSecurityScopedResource() else {
                parseNote = L10n("The file cannot be read (permissions are restricted) - try saving it locally and then selecting it.")
                return
            }
            defer { url.stopAccessingSecurityScopedResource() }

            var text: String?
            switch ext {
            case "pdf":
                let res = PPPDFText.extract(url)
                if let issue = res.issue {
                    parseNote = issue
                    return
                }
                text = res.text
            case "txt", "md":
                text = try? String(contentsOf: url, encoding: .utf8)
            case "docx":
                // DOCX 服务端解析（zip+XML 提文本，端侧零第三方库）
                if let data = try? Data(contentsOf: url) {
                    let r: APIResult<ResumeParseBox> = await app.api.postMultipart(
                        "/api/resume/parse", fileField: "file",
                        fileName: url.lastPathComponent, mimeType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
                        fileData: data, fields: [:])
                    if case .ok(let box) = r { text = box.text }
                }
            default:
                parseNote = L10n("{0} format is not supported yet - please use PDF/DOCX/TXT, or paste the text directly", ext)
                return
            }

            guard let parsed = text?.trimmingCharacters(in: .whitespacesAndNewlines), parsed.count >= 10 else {
                // 退化态① no_text_layer（扫描件/图片 PDF/乱码）——流程不断：引导黏贴，仍可手输
                parseNote = L10n("There is no text layer available for this document (scan or image PDF) - copy and paste the content as text and the judging panel will continue working")
                return
            }
            resume = parsed.count > 3000 ? String(parsed.prefix(3000)) : parsed
            inputTab = 0 // 切回文本 tab 展示已导入内容（可继续编辑）
            // v5.0 FR-50-102：退化三态检测（纯本地；检测只影响文案，导入永不阻断）
            parseNote = L10n("Imported {0} words ({1})·Draft saved", resume.count, ext.uppercased()) + degradeHint(resume)
            scheduleDraftSave()
        }
    }

    /// PDFKit 提取 PDF 文字层（扫描件无文字层 → 返回空 → 上层提示转粘贴）
    private func extractPDFText(_ url: URL) -> String? {
        PPPDFText.extract(url).text
    }

    /// v5.0 FR-50-102：退化态②③客户端提示（jumbled_order 双栏乱序 / ultra_short 超短——流程不断）
    private func degradeHint(_ text: String) -> String {
        let compact = text.trimmingCharacters(in: .whitespacesAndNewlines)
        // 超短（<100 词/字）→ 评分走学生/初级档基准（服务端同口径）
        let words = compact.components(separatedBy: .whitespacesAndNewlines).filter { !$0.isEmpty }.count
        let cjk = compact.unicodeScalars.filter { $0.value >= 0x4e00 && $0.value <= 0x9fff }.count
        if words + cjk < 100 {
            return L10n("· Short content – ​​will be judged on student/junior level basis")
        }
        // 双栏乱序（大量极短行——Canva/Word 列式导出典型）→ unclassified 候选由评审团归类重组
        let lines = compact.components(separatedBy: .newlines).filter {
            !$0.trimmingCharacters(in: .whitespaces).isEmpty && !["-", "•", "·"].contains($0.trimmingCharacters(in: .whitespaces).first.map(String.init) ?? "")
        }
        if lines.count >= 20 {
            let shortRatio = Double(lines.filter { $0.count < 12 }.count) / Double(lines.count)
            if shortRatio > 0.45 {
                return L10n("· Multi-column layout detected - imported by row, the panel will be automatically classified and reorganized")
            }
        }
        return ""
    }

    // MARK: 动作

    private func start() async {
        // v4.0 §6.1-5：开播前确认卡（同一 dig 只弹一次；次按钮返回不丢表单内容）
        if !confirmShownForThisInput() {
            showConfirmCard = true
            return
        }
        await startForReal()
    }

    /// 确认卡「开始评议」→ 真正开挖
    private func startForReal() async {
        markConfirmSeen()
        busy = true
        defer { busy = false }
        // 离场前把最后一段内容固化一次（防抖窗内点开挖的最后一改也不丢）
        if resume.count >= 10 {
            draftSaveTask?.cancel()
            let _: APIResult<ResumeDraftBox> = await app.api.request("POST", "/api/resume/draft", body: ["text": resume])
            app.resumeDraftChars = resume.count // v3.9.16：同步首页门禁
        }
        var body: [String: Any] = ["mode": mode, "resume_text": resume]
        if mode == "jd_resume" { body["jd_text"] = jd } // v3.9.16：模式由 JD 内容自动判定
        if !intent.isEmpty { body["intent"] = intent }
        app.track("feature_used", ["feature": "deepdig"])
        let r: APIResult<DigStartBox> = await app.api.request("POST", "/api/deepdig/start", body: body)
        switch r {
        case .ok(let box) where box.already_running == true:
            // v3.11.0 PRD v1.5 FR-C：already_running——同账号已有进行中深挖，服务端复用（不扣额、不重建）；
            // 静默续看：无任何弹窗/提示，直接进等待页
            goDig = true
        case .ok:
            // 新开挖：同样直接进等待页（两条路径行为一致，仅语义注释区分）
            goDig = true
        case .fail(let e):
            // v3.14.0 FR-A A7-3：深挖额度耗尽改弹情境付费墙（与面试配额一致）；其余错误保留强制弹窗
            // r43a（P0）：额度分支不再“只弹墙不留言”——内联错误条 + 付费墙双给，
            // 否则用户看到的是「彩色按钮点了没反应」（旧实现直接 return）。
            error = e
            if e.isQuota {
                // v4.0 附录 D8：.digQuota deprecated——深挖第 2 次付费触发统一走 .roundtableNewDig（白盒情境卡）
                showPaywall.wrappedValue = PaywallContext(reason: .roundtableNewDig)
                return
            }
            // v3.9.12：错误必须可见（横幅在滚动区顶部常被屏幕裁掉——曾致"点了没反应"假象）
            showFailAlert = true
        }
    }
}

// MARK: - v4.0 第一幕 hero（空桌 + 座位可点 + coach mark）

private extension PasteResumeView {

    /// §6.1 hero 区：静态圆桌插画 + 主标题 24pt + 副标 + 座位可点（角色卡 sheet）
    var heroSection: some View {
        VStack(spacing: 0) {
            ZStack(alignment: .top) {
                RTRoundtableHeroView { role in
                    Task { await openRoleIntro(role) }
                }
                if showCoachMark {
                    coachMark
                }
            }
        }
        .sheet(isPresented: $showRoleIntro) {
            RTRoleIntroSheet(roles: introRoles)
                .environmentObject(app)
        }
    }

    /// 首次进入 hero 区座位上方一次性 coach mark「点头像，看他们是谁」
    var coachMark: some View {
        VStack(spacing: 4) {
            Text(L10n("Nod to see who they are"))
                .font(PP.font(11, .semibold))
                .foregroundColor(PP.textHi)
                .padding(.horizontal, 10).padding(.vertical, 5)
                .background(Capsule().fill(PP.bgCardHi))
            Image(systemName: "arrowtriangle.down.fill")
                .font(.system(size: 8))
                .foregroundColor(PP.bgCardHi)
        }
        .padding(.top, 4)
        .onAppear {
            Task {
                try? await Task.sleep(nanoseconds: 6_000_000_000)
                withAnimation { showCoachMark = false }
            }
        }
        .onTapGesture { withAnimation { showCoachMark = false } }
    }

    func openRoleIntro(_ role: String) async {
        withAnimation { showCoachMark = false }
        let r: APIResult<RTRoleIntroBox> = await app.rtRoleIntro()
        if case .ok(let box) = r { introRoles = box.roles }
        showRoleIntro = true
    }

    // MARK: v4.2 D13 E1：投递预演快捷条（通栏细条——背景 cardShape、高约 44pt、内容 13pt textMid）

    /// 出现条件：已完成圆桌（digState reported）且特性可用（404 灰度关时隐藏）
    var screeningStripVisible: Bool {
        app.digState?.isReported == true && app.screeningAvailable != false // v5.0 FR-50-34 开闸：仅服务端 404(false) 隐藏
    }

    var screeningStrip: some View {
        Button {
            app.analyticsTrack("scr_entry_tap", payload: ["entry": "home_strip"])
            goScreening = true
        } label: {
            Text(L10n("Application screening · After getting a new JD, preview it before submitting it →"))
                .font(PP.font(13))
                .foregroundColor(PP.textMid)
                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading) // 命中区 ≥44pt
                .background(PP.bgCard.clipShape(PP.cardShape))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text(L10n("Application screening - get a new JD, preview it before submitting it")))
    }

    /// 特性可用性探测（nil 时拉一次 /screening/resumes——结果缓存 AppState 全局单源）
    func probeScreening() async {
        if app.screeningAvailable == nil {
            await app.screeningResumes()
        }
    }

    /// §6.1-5 开播前确认卡（sheet；主按钮「开始评议」/ 次按钮「返回修改」不丢表单）
    var confirmSheet: some View {
        VStack(spacing: 16) {
            Capsule().fill(PP.textLow.opacity(0.4)).frame(width: 40, height: 5).padding(.top, 10)
            Text(L10n("Confirm before broadcasting"))
                .font(PP.font(18, .bold)).foregroundColor(PP.textHi)
            // 简历前 3 行预览
            VStack(alignment: .leading, spacing: 4) {
                ForEach(Array(previewLines.enumerated()), id: \.offset) { _, line in
                    Text(line)
                        .font(PP.font(13)).foregroundColor(PP.textMid)
                        .lineLimit(1).truncationMode(.head)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(12)
            .background(RoundedRectangle(cornerRadius: 12).fill(PP.bgCard))
            // 免费/pro 分叉文案（逐字 §6.1-5）
            Text(confirmCopy)
                .font(PP.font(13)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
                .multilineTextAlignment(.center)
            // v4.2 F6.1：时长预告（诚实口径，紧随评议文案之后；11-13pt textMid）
            Text(L10n("The whole journey takes about 6 to 10 minutes"))
                .font(PP.font(12)).foregroundColor(PP.textMid)
            Button {
                showConfirmCard = false
                Task { await startForReal() }
            } label: {
                PPPrimaryButton(title: L10n("Start commenting"), loading: confirmBusy)
            }
            .buttonStyle(.plain)
            .disabled(confirmBusy)
            Button(L10n("Back to edits")) { showConfirmCard = false }
                .font(PP.font(14, .semibold)).foregroundColor(PP.textMid)
            Spacer(minLength: 12)
        }
        .padding(.horizontal, 20)
        .background(PP.bg.ignoresSafeArea())
    }

    var confirmCopy: String {
        if app.tier == "free" {
            // v4.2 F13.3：免费口径读服务端单源（digState 下发 free_digs_remaining；
            // 随包兜底 3=AppState 缺省值。口径源：server.json deepdig.free_monthly）
            return L10n("5 reviewers will start to review this resume (there are {0} free slots left this month; if the same resume is submitted repeatedly within 30 days, the last result will be directly reused)", app.freeDigsRemaining)
        }
        return L10n("5 reviewers will start reviewing this resume (no limit to members)")
    }

    var previewLines: [String] {
        let lines = resume.split(whereSeparator: \.isNewline).map(String.init).filter { !$0.trimmingCharacters(in: .whitespaces).isEmpty }
        return Array(lines.prefix(3))
    }

    func confirmShownForThisInput() -> Bool {
        // 简历文本 SHA-256 前 12 位作为「同一 dig」指纹（D7 同款口径：改一个字 = 新指纹 = 重新确认）
        let fp = sha12(resume)
        return confirmSeenDigs.contains(fp)
    }

    func markConfirmSeen() {
        let fp = sha12(resume)
        var seen = confirmSeenDigs.split(separator: ",").map(String.init)
        seen.append(fp)
        if seen.count > 8 { seen = Array(seen.suffix(8)) }   // 防无限增长
        confirmSeenDigs = seen.joined(separator: ",")
    }

    func sha12(_ s: String) -> String {
        let d = Data(s.utf8)
        let h = SHA256.hash(data: d)
        return h.prefix(6).map { String(format: "%02x", $0) }.joined()
    }
}

// MARK: - docx 类型声明（v3.10.3 编译修复）

extension UTType {
    /// UTType 没有内建 .docx 静态成员（v3.9.15 起这行一直是编译雷，此前真机构建从未走到）——
    /// 用官方 UTI「org.openxmlformats.wordprocessingml.document」声明（.docx 即 Word 2007+ 格式），
    /// 找不到时回退按扩展名匹配，最终兜底 .data（选择器仍可出 docx，服务端按扩展名分流解析）。
    static let ppDocx: UTType = UTType("org.openxmlformats.wordprocessingml.document")
        ?? UTType(filenameExtension: "docx")
        ?? .data
}
