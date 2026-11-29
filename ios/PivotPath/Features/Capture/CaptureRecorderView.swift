// CaptureRecorderView.swift — 随记录音页（v4.5 P-02）：说十秒 → 端侧转成文字 → 记下了（POST/PUT /api/captures）。
//
// 单 tap 双消费者（VADKit.onFrame → speech.feed——同 InterviewRoomView wireEngine 模式）；
// SpeechRecognizer 专用轨 onDeviceOnly=true（requiresOnDeviceRecognition——你的语音只在手机上转成文字；面试轨不动）。
// 无网可记：POST 失败 → 本地队列 pp.pending_captures → AppState.replayPendingCaptures 联网重放。
// 编辑模式（TimelineAllView「编辑」）：预填原文 + 日期，提交改 PUT /api/captures/{id}。
// 文案红线：不出现「采集/录音上传/识别引擎/转写服务/语音识别」——只说「转成文字」「帮你整理」。
import SwiftUI
import AVFoundation
#if canImport(UIKit)
import UIKit
#endif

struct CaptureRecorderView: View {
    var entry: String = "tools_tab"                 // cap_entry 口径：start_hero | tools_tab | timeline_edit
    var editCaptureID: String? = nil                // 编辑模式（PUT）；nil = 新记（POST）
    var prefillTranscript: String? = nil            // 编辑预填原文
    var prefillOccurredAt: Date? = nil             // 编辑预填日期

    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss

    // 语音场（懒装配：权限拒绝/无语音设备不武装麦克风）
    @State private var vad = VADKit()
    @State private var speech = SpeechRecognizer(onDeviceOnly: true)   // v4.5 P-02：随记轨强制端侧
    @State private var recording = false
    @State private var micLevel: Double = 0
    @State private var elapsed: Int = 0             // 已录秒数（60s 硬顶）
    @State private var recordStartedAt = Date()
    @State private var lastRecordMs = 0
    @State private var permissionDenied = false
    @State private var warmed = false
    @State private var speechUnavailable = false
    @State private var ticker: Task<Void, Never>?

    // 内容与提交
    @State private var transcript: String = ""
    // 已定稿分段累积分（SpeechRecognizer 按静音分段续听——每段 onFinal 只含该段文字；
    // 不累加的话多段录音只剩最后一段，同 FlowEngine.harvestText 的 finals.joined() 口径）
    @State private var finalizedSegs: String = ""
    @State private var occurredAt: Date = Date()
    @State private var showDatePicker = false
    @State private var saving = false
    @State private var savedNoteID: String?
    @State private var savedText = ""
    @State private var toast: String?
    @State private var capNotice: String?          // 60s 硬顶提示
    @State private var toastTask: Task<Void, Never>?
    @State private var noticeTask: Task<Void, Never>?
    // r90 合并页：问 ava 教练（一行按钮卡）+ 教练卡直嵌 + 底部唯一保存
    @State private var hasCoachCard = false
    @State private var askingCoach = false
    @State private var coachError: String?
    @State private var coachSaveToken = 0
    // r91：右上角删除这条随手记（合并页 = 记录 + 教练卡同页，删除入口放这里）
    @State private var confirmDelete = false
    @State private var deleting = false
    @State private var deleteError: String?
    // r93：编辑模式必须从服务端拉这一条的真实内容（旧实现只靠调用方传的 prefill，
    // 而列表行传的是副标题「随记」，于是点进去看到的是空白/新记页）
    @State private var loadingEdit = false
    @State private var editLoadError: String?
    @State private var editLoaded = false

    private let hardCapSec = 60                    // 60s 硬顶（自动停录）

    init(entry: String = "tools_tab",
         editCaptureID: String? = nil,
         prefillTranscript: String? = nil,
         prefillOccurredAt: Date? = nil) {
        self.entry = entry
        self.editCaptureID = editCaptureID
        _transcript = State(initialValue: prefillTranscript ?? "")
        _occurredAt = State(initialValue: prefillOccurredAt ?? Date())
    }

    private var remaining: Int { max(0, hardCapSec - elapsed) }

    /// r90 合并页：教练区只在笔记落库后出现（教练接口需要 note_id）。
    private var coachNoteID: String? { savedNoteID ?? editCaptureID }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    headerRow
                    // r94：本页就是 Ava 教练页——顶上只放一个「语音录入」按钮（录音 → 落进原文框），
                    // 新建/编辑/已问教练都走同一页，不再有任何独立小页。
                    if permissionDenied {
                        deniedCard
                    } else {
                        voiceInputRow
                    }
                    if loadingEdit {
                        HStack(spacing: 8) {
                            ProgressView().controlSize(.small)
                            Text(L10n("Loading…")).font(PP.font(11)).foregroundColor(PP.textMid)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(10)
                    }
                    if let editLoadError {
                        Text(editLoadError)
                            .font(PP.font(11)).foregroundColor(PP.red)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(10)
                            .background(PP.red.opacity(0.08).clipShape(RoundedRectangle(cornerRadius: 10)))
                    }
                    transcribeCard
                    dateCard
                    coachSection
                    actionRow
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .scrollDismissesKeyboard(.interactively)
            .ppDismissKeyboardOnTap()
            .ppKeyboardDismissBar()
            // r91：右上角删除（编辑/已保存的这条随手记才有）
            .toolbar {
                if let nid = coachNoteID {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button {
                            confirmDelete = true
                        } label: {
                            if deleting {
                                ProgressView().controlSize(.small)
                            } else {
                                Image(systemName: "trash")
                                    .font(.system(size: 15, weight: .semibold))
                                    .foregroundColor(PP.red)
                            }
                        }
                        .disabled(deleting)
                        .accessibilityIdentifier("capture.page.delete")
                        .accessibilityLabel(L10n("Delete note"))
                    }
                }
            }
            .alert(L10n("Delete this note?"), isPresented: $confirmDelete) {
                Button(L10n("Delete"), role: .destructive) { Task { await deleteNote() } }
                Button(L10n("Cancel"), role: .cancel) { }
            } message: {
                Text(L10n("The note and its Brag material will be removed. This cannot be undone."))
            }
            .task {
                #if DEBUG
                if ProcessInfo.processInfo.environment["PP_QA_COACH_MERGE"] == "1" {
                    // r90 QA：合并记录页（笔记已落库 + QA 教练卡），不请求麦克风/接口。
                    transcript = "Led the payment migration to Go microservices; p95 dropped from 420 to 260 ms and failed captures fell 38%."
                    savedNoteID = "qa-note"
                    return
                }
                if ProcessInfo.processInfo.environment["PP_QA_CAPTURE_AUTOSAVE"] == "1",
                   editCaptureID == nil, savedNoteID == nil {
                    try? await Task.sleep(nanoseconds: 1_200_000_000)
                    if transcript.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        transcript = "Led the payment migration to a new provider, cut checkout latency by 38%, and mentored two engineers."
                    }
                    save()
                    return
                }
                #endif
                // r93：编辑已有随手记 → 先用服务端内容填满（正文 + 日期），
                // 不再依赖调用方传进来的 prefill（列表行传的是副标题「随记」）。
                if let id = editCaptureID, !editLoaded {
                    await loadEditRecord(id)
                    return
                }
                app.analyticsTrack("cap_entry", payload: ["entry": entry]) // payload 不含随记内容（隐私红线）
                let granted = await SpeechRecognizer.requestPermission()
                permissionDenied = !granted
                if granted, !warmed {
                    await speech.warmUp()
                    warmed = true
                }
                wireCallbacks()
            }
            .onReceive(speech.$unavailable) { speechUnavailable = $0 }
            .onDisappear { teardown() }
            .sheet(isPresented: $showDatePicker) { datePickerSheet }
        }
    }

    // MARK: 标题行（说给 App 听 + 关闭 ×）

    private var headerRow: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 10) {
                // 整个随手记只有这一页：Ava 教练页（原文 + 教练卡 + 保存 + 删除）。
                // 不再有「Tell the App / Edit this note」两种形态。
                Text(L10n("Ava coach"))
                    .font(PP.font(20, .bold)).foregroundColor(PP.textHi)
                Spacer()
                // r45f：关闭不再只是低对比图标——带文字 + 描边 + ≥44pt 命中区。
                Button {
                    ppHideKeyboard()
                    finish()
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: "xmark").font(.system(size: 12, weight: .bold))
                        Text(L10n("Close")).font(PP.font(PP.bodySmSize, .semibold))
                    }
                    .foregroundColor(PP.textMid)
                    .padding(.horizontal, 12)
                    .frame(minHeight: 44)
                    .background(PP.bgCardHi.clipShape(Capsule()))
                    .overlay(Capsule().stroke(PP.textLow.opacity(0.35), lineWidth: 1))
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("capture.close")
            }
            Text(L10n("Speak or type the original words, then ask the coach. Your original words stay exportable."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
        }
    }

    // MARK: 录音卡（电平条 + 倒计时 + 大圆钮）

    /// r94：一行式「语音录入」——录音中显示电平 + 剩余秒数，点击即停；文字直接落进上面的原文框。
    private var voiceInputRow: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 10) {
                Button {
                    if recording { stopRecording() } else { startRecording() }
                } label: {
                    HStack(spacing: 8) {
                        Image(systemName: recording ? "stop.fill" : "mic.fill")
                            .font(.system(size: 15, weight: .bold))
                        Text(recording ? L10n("Click to end") : L10n("Voice input"))
                            .font(PP.font(14, .semibold))
                    }
                    .foregroundColor(PP.onAccent)
                    .padding(.horizontal, 16)
                    .frame(minHeight: 44)
                    .background((recording ? PP.red : PP.accent).clipShape(Capsule()))
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("capture.record.start")

                if recording {
                    ProgressView(value: micLevel).tint(PP.accentText)
                    Text(String(format: "%02d:%02d", remaining / 60, remaining % 60))
                        .font(PP.font(12, .bold)).foregroundColor(remaining <= 5 ? PP.red : PP.textMid)
                        .monospacedDigit()
                } else {
                    Text(L10n("Just say ten seconds is enough"))
                        .font(PP.font(11)).foregroundColor(PP.textLow)
                    Spacer(minLength: 0)
                }
            }
            if speechUnavailable {
                Text(L10n("Speech-to-text is temporarily unavailable on this device—the same goes for direct typing."))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
            }
        }
        .modifier(PP.cardBG())
    }

    private var recordCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 10) {
                ProgressView(value: micLevel)
                    .tint(recording ? PP.accentText : PP.textLow)
                Text(String(format: "%02d:%02d", remaining / 60, remaining % 60))
                    .font(PP.font(13, .bold)).foregroundColor(remaining <= 5 && recording ? PP.red : PP.textMid)
                    .monospacedDigit()
            }
            HStack {
                Spacer()
                recordButton
                Spacer()
            }
            Text(L10n("Just say ten seconds is enough"))
                .font(PP.font(12)).foregroundColor(PP.textLow)
                .frame(maxWidth: .infinity)
            if speechUnavailable {
                Text(L10n("Speech-to-text is temporarily unavailable on this device—the same goes for direct typing."))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                    .frame(maxWidth: .infinity)
            }
        }
        .modifier(PP.cardBG())
    }

    private var recordButton: some View {
        Button {
            if recording { stopRecording() } else { startRecording() }
        } label: {
            VStack(spacing: 6) {
                ZStack {
                    Circle().fill((recording ? PP.red : PP.accent).opacity(0.16))
                        .frame(width: 96, height: 96)
                    Circle().fill(recording ? PP.red : PP.accent)
                        .frame(width: 72, height: 72)
                    Image(systemName: recording ? "stop.fill" : "mic.fill")
                        .font(.system(size: 26, weight: .bold))
                        .foregroundColor(PP.onAccent)
                }
                Text(recording ? L10n("Click to end") : L10n("Click to start"))
                    .font(PP.font(13, .semibold))
                    .foregroundColor(recording ? PP.red : PP.accentText)
            }
        }
        .buttonStyle(.plain)
        .frame(minHeight: 44)
        .accessibilityIdentifier("capture.record.start")
    }

    // MARK: 权限拒绝说明屏（语音不可用不阻塞——手输入口照常）

    private var deniedCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            Label(L10n("Speak to the app - your voice is only converted to text on your phone"), systemImage: "lock.shield.fill")
                .font(PP.font(14, .bold)).foregroundColor(PP.textHi)
            Text(L10n("Open the settings and turn on the microphone permission to speak; if you don't turn it on, there will be no delay - just type it down below."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
            Button {
                openSettings()
            } label: {
                Label(L10n("Go to settings"), systemImage: "gearshape.fill")
                    .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                    .padding(.horizontal, 14).padding(.vertical, 10)
                    .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 11)))
            }
            .buttonStyle(.plain)
            .frame(minHeight: 44)
        }
        .modifier(PP.cardBG())
    }

    // MARK: 转写区（TextEditor 可编辑 + 识别中占位行）

    private var transcribeCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(L10n("Convert to text")).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                Spacer()
                if !transcript.isEmpty {
                    Text(L10n("{0} words", transcript.count))   // v5.0.6：增长过程可见，用户能确认没被覆盖
                        .font(PP.font(10)).foregroundColor(PP.textLow)
                        .monospacedDigit()
                }
                if transcribing && transcript.isEmpty {
                    HStack(spacing: 6) {
                        ProgressView().tint(PP.accentText).scaleEffect(0.7)
                        Text(L10n("Converting to text...")).font(PP.font(11)).foregroundColor(PP.textLow)
                    }
                }
            }
            ZStack(alignment: .topLeading) {
                TextEditor(text: $transcript).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                    .font(PP.font(15))
                    .foregroundColor(PP.textHi)
                    .frame(minHeight: 130)
                    .scrollContentBackground(.hidden)
                    .padding(10)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous)))
                    .accessibilityIdentifier("capture.note.editor")
                if transcript.isEmpty && !transcribing {
                    Text(L10n("Say whatever comes to mind - you can also type directly"))
                        .font(PP.font(13)).foregroundColor(PP.textLow)
                        .padding(.top, 18).padding(.leading, 16)
                        .allowsHitTesting(false)
                }
            }
            Text(L10n("Everything you say can be exported and deleted; the App helps you organize it into a summary"))
                .font(PP.font(11)).foregroundColor(PP.textLow)
        }
        .modifier(PP.cardBG())
    }

    private var transcribing: Bool { recording && !speechUnavailable }

    // MARK: 日期行（默认今天；可改 occurred_at）

    private var dateCard: some View {
        Button {
            showDatePicker = true
        } label: {
            HStack(spacing: 10) {
                Image(systemName: "calendar")
                    .font(.system(size: 15)).foregroundColor(PP.accentText)
                Text(occurredAtText)
                    .font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                Spacer()
                Image(systemName: "chevron.right").font(.system(size: 12)).foregroundColor(PP.textLow)
            }
            .padding(12)
            .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
        }
        .buttonStyle(.plain)
        .frame(minHeight: 44)
    }

    private var occurredAtText: String {
        Calendar.current.isDateInToday(occurredAt) ? L10n("Happened today") : Self.dateText(occurredAt)
    }

    private var datePickerSheet: some View {
        NavigationStack {
            DatePicker(L10n("Occurrence date"), selection: $occurredAt, displayedComponents: .date)
                .datePickerStyle(.graphical)
                .padding(16)
                .frame(maxWidth: 420)
                .background(PP.bg.ignoresSafeArea())
                .navigationTitle(L10n("It happened on that day"))
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .confirmationAction) { Button(L10n("Alright")) { showDatePicker = false } }
                }
        }
                .presentationDetents([.medium, .large])
    }

    // MARK: r90 合并页教练区（问 Ava 教练一行按钮卡 + 原 Ava 卡整体内容）

    /// r94：教练区常驻（空记录也有），点「问教练」时若这条还没落库，先用当前原文建这条再问。
    private var coachSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            Button {
                Task {
                    guard let id = await ensureNoteID() else { return }
                    await askCoach(noteID: id)
                }
            } label: {
                HStack(spacing: 6) {
                    if askingCoach { ProgressView().controlSize(.mini) }
                    Image(systemName: "sparkles")
                    Text(hasCoachCard ? L10n("Ask Ava coach again") : L10n("Ask Ava coach"))
                }
                .font(PP.font(14, .semibold))
                .foregroundColor(hasCoachCard ? PP.accentText : PP.onColor)
                .frame(maxWidth: .infinity, minHeight: 46)
                .background((hasCoachCard ? PP.bgCardHi : PP.accent).clipShape(RoundedRectangle(cornerRadius: 12)))
            }
            .buttonStyle(.plain)
            .disabled(askingCoach)
            .accessibilityIdentifier(hasCoachCard ? "capture.coach.again" : "capture.coach.ask")
            Text(L10n("Each coach ask uses 1 AI credit"))
                .font(PP.font(10)).foregroundColor(PP.textLow)
                .frame(maxWidth: .infinity, alignment: .center)
            if let coachError {
                Text(coachError).font(PP.font(11)).foregroundColor(PP.red)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            // r94：只要这条已落库就渲染教练卡（卡片自己按 note_id 拉内容）。
            // 已问过教练 → 进来直接看到生成内容；没问过 → 卡片自身在嵌入态不渲染，由上面按钮触发。
            if let nid = coachNoteID {
                CoachDetailCardView(noteID: nid,
                                    bragText: transcript,
                                    hideAskButton: true,
                                    hideSaveButton: true,
                                    saveToken: coachSaveToken,
                                    onCardStateChanged: { hasCoachCard = $0 })
            }
        }
    }

    /// r94：问教练前保证这条已落库；返回可用的 note id（失败时提示并返回 nil）。
    private func ensureNoteID() async -> String? {
        if let nid = coachNoteID { return nid }
        let text = transcript.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else {
            showToast(L10n("Say something first, or type a few words"))
            return nil
        }
        let r: APIResult<CaptureSaveBox> = await app.api.request(
            "POST", "/api/captures",
            body: ["transcript_text": text, "occurred_at": Self.iso(occurredAt)])
        switch r {
        case .ok(let box):
            savedNoteID = box.capture.id
            NotificationCenter.default.post(name: .ppCaptureChanged, object: box.capture.id)
            hasCoachCard = false
            return box.capture.id
        case .fail(let e):
            coachError = e.message.isEmpty ? L10n("Couldn't save this note") : e.message
            return nil
        }
    }

    private func coachAskSection(noteID: String) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Button {
                Task { await askCoach(noteID: noteID) }
            } label: {
                HStack(spacing: 6) {
                    if askingCoach { ProgressView().controlSize(.mini) }
                    Image(systemName: "sparkles")
                    Text(hasCoachCard ? L10n("Ask Ava coach again") : L10n("Ask Ava coach"))
                }
                .font(PP.font(14, .semibold))
                .foregroundColor(hasCoachCard ? PP.accentText : PP.onColor)
                .frame(maxWidth: .infinity, minHeight: 46)
                .background((hasCoachCard ? PP.bgCardHi : PP.accent).clipShape(RoundedRectangle(cornerRadius: 12)))
            }
            .buttonStyle(.plain)
            .disabled(askingCoach)
            .accessibilityIdentifier(hasCoachCard ? "capture.coach.again" : "capture.coach.ask")
            Text(L10n("Each coach ask uses 1 AI credit"))
                .font(PP.font(10)).foregroundColor(PP.textLow)
                .frame(maxWidth: .infinity, alignment: .center)
            if let coachError {
                Text(coachError).font(PP.font(11)).foregroundColor(PP.red)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            if hasCoachCard {
                CoachDetailCardView(noteID: noteID,
                                    bragText: transcript,
                                    hideAskButton: true,
                                    hideSaveButton: true,
                                    saveToken: coachSaveToken,
                                    onCardStateChanged: { hasCoachCard = $0 })
            }
        }
    }

    /// 问教练：首次不传 user_update（服务端读笔记原文）；再问一次 → 当前内容作为提示词内容部分。
    private func askCoach(noteID: String) async {
        guard !askingCoach else { return }
        askingCoach = true
        coachError = nil
        let r = await BragCoachAPI.shared.ask(
            noteID: noteID,
            userUpdate: hasCoachCard ? transcript.trimmingCharacters(in: .whitespacesAndNewlines) : "")
        askingCoach = false
        switch r {
        case .ok:
            hasCoachCard = true
            NotificationCenter.default.post(name: .ppCoachUpdated, object: noteID)
        case .fail(let e):
            coachError = e.message
        }
    }

    // MARK: 操作行（保存——页面最底部唯一保存动作）

    private var actionRow: some View {
        VStack(spacing: 10) {
            if let capNotice {
                noticeRow(capNotice, tint: PP.yellow)
            }
            if let toast {
                noticeRow(toast, tint: PP.accentText)
            }
            Button {
                save()
            } label: {
                PPPrimaryButton(title: saving ? L10n("Saving…") : L10n("Save"), loading: saving)
            }
            .disabled(saving || transcript.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            .buttonStyle(.plain)
            .accessibilityIdentifier("capture.save")
        }
    }

    private func noticeRow(_ text: String, tint: Color) -> some View {
        Label(text, systemImage: text == capNotice ? "clock.fill" : "info.circle.fill")
            .font(PP.font(12)).foregroundColor(tint)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(10)
            .background(tint.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 10)))
    }

    // MARK: 录音状态机

    /// v5.0.6：增长式合并（ASR 分段续听的核心修复）。
    /// - 引擎给「整场累计」：b.hasPrefix(a) → 直接用 b；
    /// - 引擎给「本段」：a + b；若首尾有重叠，去掉重叠；
    /// - 中英混排：英文词之间补空格，中文不补。
    private func mergeTranscript(_ base: String, _ addition: String) -> String {
        let a = base.trimmingCharacters(in: .whitespacesAndNewlines)
        let b = addition.trimmingCharacters(in: .whitespacesAndNewlines)
        if b.isEmpty { return a }
        if a.isEmpty { return b }
        if b.hasPrefix(a) { return b }                 // 累计式：新的已包含旧全文
        if a.hasSuffix(b) { return a }                 // 重复段：丢弃
        let maxOverlap = min(a.count, b.count, 24)
        if maxOverlap >= 3 {
            for k in stride(from: maxOverlap, through: 3, by: -1) {
                if String(a.suffix(k)) == String(b.prefix(k)) {
                    return a + String(b.dropFirst(k))  // 去掉重复接缝
                }
            }
        }
        let needsSpace = (a.last?.isASCII == true) && (b.first?.isASCII == true)
        return a + (needsSpace ? " " : "") + b
    }

    /// 单 tap 双消费者（VADKit.onFrame → speech.feed——识别喂流；同 InterviewRoomView wireEngine 现成模式）
    private func wireCallbacks() {
        vad.onFrame = { buffer in
            speech.feed(buffer)
        }
        vad.onLevel = { lvl in
            micLevel = lvl
        }
        speech.onPartial = { text in
            // v5.0.6：增长式记录——当前段 partial 拼在已定稿段之后；merge 同时兼容
            // 「partial 只是本段」与「partial 是整场累计」两种引擎语义，绝不回退覆盖。
            if recording, !text.isEmpty { transcript = mergeTranscript(finalizedSegs, text) }
        }
        speech.onFinal = { text in
            if !text.isEmpty {
                finalizedSegs = mergeTranscript(finalizedSegs, text)
                transcript = finalizedSegs
            }
        }
    }

    private func startRecording() {
        Task { await startRecordingTask() }
    }

    private func startRecordingTask() async {
        guard !permissionDenied, !recording else { return }
        capNotice = nil
        toast = nil
        if !warmed {
            await speech.warmUp()
            warmed = true
        }
        do {
            try vad.startMic()
            vad.setObserve(true)   // 电平相位（判停交给大圆钮 + 60s 硬顶——不武装 VAD 自动停）
            speech.startSegments()
            recording = true
            // v5.0.6：再次点麦克风是「继续补充」，不是覆盖已有文字——
            // 把文本框里已有内容作为已定稿前缀，后续 ASR 只往后长。
            finalizedSegs = transcript.trimmingCharacters(in: .whitespacesAndNewlines)
            elapsed = 0
            recordStartedAt = Date()
            app.analyticsTrack("cap_record_start")   // payload 不含随记内容（隐私红线）
            startTicker()
        } catch {
            showToast(L10n("Microphone startup fails - same goes for direct typing"))
        }
    }

    private func stopRecording(hitCap: Bool = false) {
        guard recording else { return }
        recording = false
        stopTicker()
        lastRecordMs = Int(Date().timeIntervalSince(recordStartedAt) * 1000)
        speech.stopSegments()
        vad.setObserve(false)
        vad.stopMic()
        micLevel = 0
        // 转写失败（录了 ≥2s 却没字）：toast 可重试；手敲文字照常走「记下了」
        if transcript.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, lastRecordMs >= 2000, !speech.unavailable {
            showToast(L10n("Didn't hear clearly, try again"))
            app.analyticsTrack("cap_transcribe_fail")
        }
        if hitCap {
            capNotice = L10n("It’s 60 seconds, remember this first?")
            noticeTask?.cancel()
            noticeTask = Task {
                try? await Task.sleep(nanoseconds: 6_000_000_000)
                if !Task.isCancelled { capNotice = nil }
            }
        }
    }

    /// 60s 硬顶倒计时（≥55s 红显由 remaining 驱动）
    private func startTicker() {
        stopTicker()
        ticker = Task { @MainActor in
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 1_000_000_000)
                if Task.isCancelled { break }
                elapsed += 1
                if elapsed >= hardCapSec {
                    stopRecording(hitCap: true)
                    break
                }
            }
        }
    }

    private func stopTicker() {
        ticker?.cancel()
        ticker = nil
    }

    private func showToast(_ text: String) {
        toast = text
        toastTask?.cancel()
        toastTask = Task {
            try? await Task.sleep(nanoseconds: 3_000_000_000)
            if !Task.isCancelled { toast = nil }
        }
    }

    // MARK: 提交（POST 新记 / PUT 编辑；无网入本地队列）

    private func save() {
        let text = transcript.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        if recording { stopRecording() }
        saving = true
        Task {
            let ok = await submit(text)
            if ok {
                showToast(L10n("Saved"))
                if hasCoachCard { coachSaveToken += 1 }  // r90：底部保存一并落库教练草稿（唯一保存动作）
            }
        }
    }

    /// 提交（POST 新记 / PUT 编辑）。成功后留在本页（教练区出现/刷新），不自动关闭。
    private func submit(_ text: String) async -> Bool {
        let iso = Self.iso(occurredAt)
        // r98：这条可能已经被「问教练」自动建过（ensureNoteID）——有 id 就更新，不能再 POST 一条。
        // 旧实现只看 editCaptureID，于是"先问教练再保存"会写两条（真机实测 26 秒内两条重复记录）。
        if let id = editCaptureID ?? savedNoteID {
            let r: APIResult<CaptureRecord> = await app.api.request("PUT", "/api/captures/\(id)",
                                                                    body: ["transcript_text": text, "occurred_at": iso])
            switch r {
            case .ok:
                app.analyticsTrack("cap_record_done", payload: ["duration_ms": lastRecordMs])
                saving = false
                savedText = text
                savedNoteID = id   // 必须用实际写入的 id（可能是「问教练」时自动建的那条）
                // r91：编辑落库后广播——随手记列表/全部页/首页计数即时重拉（旧实现返回后还是旧文案）。
                NotificationCenter.default.post(name: .ppCaptureChanged, object: id)
                return true
            case .fail(let e):
                saving = false
                showToast(e.message.isEmpty ? L10n("Didn't remember it - try again") : e.message)
                return false
            }
        }
        let r: APIResult<CaptureSaveBox> = await app.api.request("POST", "/api/captures",
                                                                  body: ["transcript_text": text, "occurred_at": iso])
        switch r {
        case .ok(let box):
            app.analyticsTrack("cap_record_done", payload: ["duration_ms": lastRecordMs])
            saving = false
            savedText = text
            savedNoteID = box.capture.id
            NotificationCenter.default.post(name: .ppCaptureChanged, object: box.capture.id)
            return true
        case .fail(let e):
            saving = false
            if e.code == "NETWORK" {
                // 无网可记：入本地队列，联网由 AppState 重放（成功即移除）
                app.enqueuePendingCapture(PendingCapture(transcript_text: text, occurred_at: iso,
                                                         origin: "capture", origin_ref: entry))
                showToast(L10n("Not connected to the Internet - save this on your phone first, and the network will automatically replenish it when it comes."))
                dismiss()
                return true
            }
            showToast(e.message.isEmpty ? L10n("Didn't remember it - try again") : e.message)
            return false
        }
    }

    /// r93：拉取这条随手记的真实内容（正文 + 发生日期）。失败时显示错误，不静默显示空白页。
    private func loadEditRecord(_ id: String) async {
        loadingEdit = true
        editLoadError = nil
        defer { loadingEdit = false; editLoaded = true }
        let r: APIResult<CaptureRecord> = await app.api.request("GET", "/api/captures/\(id)")
        switch r {
        case .ok(let rec):
            transcript = rec.transcript_text
            if let d = TimelineFmt.parseISO(rec.occurred_at) { occurredAt = d }
            finalizedSegs = rec.transcript_text
        case .fail(let e):
            editLoadError = e.message.isEmpty
                ? L10n("Couldn't load this note — pull back and try again")
                : e.message
        }
    }

    // MARK: 收场

    /// r91：删除这条随手记（软删；服务端级联删 source=capture 的 Brag 素材）。
    /// 成功后广播刷新并退出本页；失败只在页内提示，不吞错。
    private func deleteNote() async {
        guard let nid = coachNoteID, !deleting else { return }
        deleting = true
        deleteError = nil
        let r: APIResult<CaptureDeleteBox> = await app.api.request("DELETE", "/api/captures/\(nid)")
        deleting = false
        switch r {
        case .ok:
            NotificationCenter.default.post(name: .ppCaptureChanged, object: nid)
            dismiss()
        case .fail(let e):
            deleteError = e.message.isEmpty ? L10n("Delete failed - try again") : e.message
            showToast(deleteError ?? L10n("Delete failed - try again"))
        }
    }

    private func finish() {
        if recording { stopRecording() }
        dismiss()
    }

    private func teardown() {
        // 断开接线闭包（捕获视图结构体副本 → 持 @State 装箱对象 → 与引擎对象成环——不清空则泄漏）
        vad.onFrame = nil
        vad.onLevel = nil
        speech.onPartial = nil
        speech.onFinal = nil
        stopTicker()
        speech.shutdown()
        vad.setObserve(false)
        vad.stopMic()   // 幂等（generation 门牌防僵尸回调）
        toastTask?.cancel()
        noticeTask?.cancel()
    }

    private func openSettings() {
        #if canImport(UIKit)
        if let url = URL(string: UIApplication.openSettingsURLString) {
            UIApplication.shared.open(url)
        }
        #endif
    }

    // MARK: 格式

    private static func iso(_ date: Date) -> String {
        let f = ISO8601DateFormatter()
        return f.string(from: date)   // UTC RFC3339（与服务端 timeline 游标同格式）
    }

    private static func dateText(_ date: Date) -> String {
        let f = DateFormatter()
        f.dateFormat = "yyyy-MM-dd"
        return f.string(from: date)
    }
}
