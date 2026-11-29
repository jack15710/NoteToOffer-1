// ScreeningEntryView.swift — v4.2 D13 投递预演 · 入口页（JD 粘贴 + 简历选择器 + 意向可选）。
//
// 入参：可选预绑定简历（E2 来源：{dig_id 或 history_id, label}；nil = 打开选择器——is_default 行默认选中）。
// 三入口（scr_entry_tap entry 枚举）：home_strip（PasteResumeView hero 下快捷条）/
// minutes_exit（第四幕两出口：1+1 两份简历就绪行 + 纪要 P3 区次级行）/ resume_hub（简历中枢「新预演」）。
// 等待页（紧凑 sheet，不走圆桌剧场）：AI 初筛官头像（蓝环 + 扫描仪意象——复用 RTRoleAvatar("ai_screen")）+
//   三态文案轮换「正在解码 JD」→「正在逐条对照」→「正在整理报告」（每态约 5s；禁打字机动效/机器词族）+
//   底部 11pt textLow「约 20 秒」。2s 轮询；60s 客户端兜底转失败卡（重试 = 再 POST 同参 + 返回）。
// 服务端契约：POST /api/deepdig/screening；201 新建 / 200 reused（7 天内同 (简历, JD 归一化) 复用）；
//   INVALID_JD(400)「再贴完整一点的 JD，对照才准」/ RATE_LIMITED(429) / QUOTA_EXCEEDED(429) / NOT_FOUND(404)。
import SwiftUI

struct ScreeningEntryView: View {
    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) var showPaywall

    /// E2 来源预绑定（nil = 打开选择器）
    var prebound: ScreeningSourceRef? = nil
    /// scr_entry_tap / scr_start 的 entry 口径（home_strip | minutes_exit | resume_hub）
    var entry: String = "home_strip"

    // 简历选择器数据
    @State private var rows: [ScreeningResumeRow]?
    @State private var selected: ScreeningResumeRow?
    @State private var unavailable = false      // 404 → 特性灰度关
    @State private var loadError: APIError?

    @State private var jd = ""
    @State private var intent = ""
    @State private var showWait = false
    @State private var goReport = false
    @State private var reportedBox: ScreeningStatusBox?

    /// 服务端 INVALID_JD 同款门槛（jd_min_chars）
    private let jdMinChars = 50

    private var jdCount: Int {
        jd.trimmingCharacters(in: .whitespacesAndNewlines).count
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                header
                if unavailable {
                    unavailableCard
                } else {
                    resumePicker
                    jdEditor
                    intentField
                    startButton
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Application rehearsal"))
        .navigationBarTitleDisplayMode(.inline)
        .scrollDismissesKeyboard(.interactively)
        .ppDismissKeyboardOnTap()
        .ppKeyboardDismissBar()
        .task {
            await loadResumes()
        }
        .navigationDestination(isPresented: $goReport) {
            ScreeningView(screeningID: reportedBox?.screening_id, preload: reportedBox)
        }
        // 等待页：紧凑 sheet（不走圆桌剧场）——POST/轮询/重试全在 sheet 内闭环
        .sheet(isPresented: $showWait) {
            ScreeningWaitSheet(
                source: currentSource,
                jdText: jd,
                intent: intent.isEmpty ? nil : intent,
                entry: entry,
                fingerprintHint: currentFingerprint,
                onDone: { box in
                    showWait = false
                    reportedBox = box
                    goReport = true
                },
                onBack: {
                    showWait = false
                },
                onQuota: {
                    // QUOTA_EXCEEDED → 先收 sheet 再弹墙（同屏双 sheet 呈现冲突规避）
                    showWait = false
                    showPaywall.wrappedValue = PaywallContext(reason: .screeningFull)
                })
                .environmentObject(app)
                .presentationDetents([.height(360)])
        }
    }

    // MARK: 页头

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(L10n("When you get a new JD, rehearse it before submitting it."))
                .font(PP.font(20, .bold)).foregroundColor(PP.textHi)
            Text(L10n("Paste a target JD and pick a resume version — about 20 seconds later you get a comparison report: every JD requirement checked against your resume evidence (matched / missing / redundant) + AI screener notes + three quick fixes."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .modifier(PP.cardBG())
    }

    // MARK: 404 灰度关

    private var unavailableCard: some View {
        VStack(spacing: 12) {
            Image(systemName: "clock.badge.exclamationmark")
                .font(.system(size: 30)).foregroundColor(PP.textLow)
            Text(L10n("Application screening is not available yet"))
                .font(PP.font(16, .bold)).foregroundColor(PP.textHi)
            Text(L10n("It’s not your account’s turn for this edition yet – put your resume on the judging table, which will light up when the preview opens."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 36)
        .modifier(PP.cardBG())
    }

    // MARK: 简历选择器（/screening/resumes 行列表）

    private var resumePicker: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Which resume to compare with")).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)

            if let loadError {
                PPErrorBanner(error: loadError)
                Button {
                    Task { await loadResumes() }
                } label: {
                    Text(L10n("Retry")).font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                }
                .buttonStyle(.plain)
            } else if rows == nil {
                HStack(spacing: 8) {
                    ProgressView().tint(PP.accentText)
                    Text(L10n("Retrieving your resume version...")).font(PP.font(12)).foregroundColor(PP.textLow)
                }
                .padding(.vertical, 14)
            } else if rows?.isEmpty == true {
                Text(L10n("There is no resume version to compare with – complete a roundtable review first"))
                    .font(PP.font(12)).foregroundColor(PP.textLow)
                    .padding(.vertical, 12)
            } else {
                ForEach(rows ?? []) { row in
                    resumeRow(row)
                }
            }
        }
        .modifier(PP.cardBG())
    }

    private func resumeRow(_ row: ScreeningResumeRow) -> some View {
        let isSelected = selected?.id == row.id
        return Button {
            selected = row
        } label: {
            HStack(alignment: .top, spacing: 10) {
                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 6) {
                        Text(row.label ?? L10n("Unnamed version"))
                            .font(PP.font(13, .semibold))
                            .foregroundColor(PP.textHi)
                            .lineLimit(1)
                        if row.is_default == true {
                            PPBadge(text: L10n("Recent roundtable revisions"), tint: PP.green)
                        }
                    }
                    Text(L10n("Already edited at {0} · Recent roundtable {1}", row.edited_count ?? 0, String((row.last_roundtable_at ?? "—").prefix(10))))
                        .font(PP.font(10)).foregroundColor(PP.textLow)
                        .lineLimit(1)
                }
                Spacer(minLength: 0)
                if isSelected {
                    Image(systemName: "checkmark.circle.fill")
                        .font(.system(size: 15))
                        .foregroundColor(PP.accentText)
                }
            }
            .padding(11)
            .frame(maxWidth: .infinity, minHeight: 44, alignment: .top) // 命中区 ≥44pt
            .background(RoundedRectangle(cornerRadius: 12)
                .fill(isSelected ? PP.accent.opacity(0.12) : PP.bgCardHi))
            .overlay(RoundedRectangle(cornerRadius: 12)
                .strokeBorder(isSelected ? PP.accent.opacity(0.6) : Color.clear, lineWidth: 1.5))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text(L10n("{0}, edited at {1} {2}", row.label ?? L10n("Resume versions"), row.edited_count ?? 0, isSelected ? L10n(", selected") : "")))
    }

    // MARK: JD 粘贴框（≥50 字校验）

    private var jdEditor: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(L10n("Target position JD")).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                Spacer()
                Text(L10n("{0} words · ≥{1} words", jdCount, jdMinChars))
                    .font(PP.font(10))
                    .foregroundColor(jdCount >= jdMinChars ? PP.green : PP.textLow)
            }
            TextEditor(text: $jd).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                .font(PP.font(14))
                .frame(minHeight: 150)
                .scrollContentBackground(.hidden)
                .overlay(alignment: .topLeading) {
                    if jd.isEmpty {
                        Text(L10n("Paste the entire paragraph - keep all the responsibilities, requirements, and extra points, and compare them one by one to be accurate."))
                            .font(PP.font(13)).foregroundColor(PP.textLow).padding(14).allowsHitTesting(false)
                    }
                }
                .padding(8)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 13)))
            // 不足 50 字：与服务端 INVALID_JD 同句（再贴完整一点的 JD，对照才准）
            if jdCount > 0 && jdCount < jdMinChars {
                Label(L10n("Paste a more complete JD for comparison."), systemImage: "info.circle.fill")
                    .font(PP.font(10)).foregroundColor(PP.yellow)
            } else if jdCount >= jdMinChars {
                Label(L10n("JD is ready - check them one by one after starting the rehearsal"), systemImage: "checkmark.circle.fill")
                    .font(PP.font(10)).foregroundColor(PP.green)
            }
        }
        .modifier(PP.cardBG())
    }

    // MARK: 意向（可选单行）

    private var intentField: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(L10n("Directional intention (optional)")).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
            TextField(L10n("e.g. moving from sales to solutions / customer success"), text: $intent)
                .font(PP.font(14))
                .padding(11)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
        }
        .modifier(PP.cardBG())
    }

    // MARK: 开始预演（主按钮 52pt → 等待 sheet 内 POST → scr_start → 轮询）

    private var startButton: some View {
        VStack(alignment: .leading, spacing: 8) {
            Button {
                guard selected != nil, jdCount >= jdMinChars else { return }
                showWait = true
            } label: {
                PPPrimaryButton(title: L10n("Start rehearsal"))
            }
            .buttonStyle(.plain)
            .disabled(selected == nil || jdCount < jdMinChars)
            if selected == nil, rows != nil, rows?.isEmpty != true {
                Text(L10n("First select a resume version above"))
                    .font(PP.font(12)).foregroundColor(PP.textLow)
            }
        }
    }

    // MARK: 数据与选择

    private func loadResumes() async {
        let r: APIResult<ScreeningResumesBox> = await app.screeningResumes()
        switch r {
        case .ok(let box):
            rows = box.resumes
            selectInitial()
        case .fail(let e):
            if e.code == "NOT_FOUND" {
                unavailable = true // 特性灰度关
            } else {
                loadError = e
            }
        }
    }

    /// 预绑定优先（dig_id / history_id 精确匹配 → sourceHint 行）→ is_default 行 → 首行
    private func selectInitial() {
        let list = rows ?? []
        if let pb = prebound {
            if let m = list.first(where: { ($0.dig_id != nil && $0.dig_id == pb.digID) || ($0.history_id != nil && $0.history_id == pb.historyID) }) {
                selected = m
                return
            }
            if let hint = pb.sourceHint, let m = list.first(where: { $0.source == hint }) {
                selected = m
                return
            }
        }
        if let def = list.first(where: { $0.is_default == true }) {
            selected = def
            return
        }
        selected = list.first
    }

    /// 当前选择的 source 参数（二选一非空——dig 行带 dig_id，history 行带 history_id）
    private var currentSource: ScreeningSourceRef {
        ScreeningSourceRef(digID: selected?.dig_id, historyID: selected?.history_id, label: selected?.label)
    }

    /// scr_start 埋点指纹（= used_text_hash 尾 8 位——选择器行的 text_hash 即服务端 used 口径；
    /// 201 响应不带 used_text_hash，先用手；行缺 hash 时由等待页首次轮询兑底）
    private var currentFingerprint: String? {
        guard let h = selected?.text_hash, h.count >= 8 else { return nil }
        return String(h.suffix(8))
    }
}

// MARK: - 等待页（紧凑 sheet：POST + 2s 轮询 + 60s 兜底 + 失败卡重试）

struct ScreeningWaitSheet: View {
    @EnvironmentObject var app: AppState
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    let source: ScreeningSourceRef
    let jdText: String
    let intent: String?
    let entry: String
    let fingerprintHint: String?
    let onDone: (ScreeningStatusBox) -> Void
    let onBack: () -> Void
    let onQuota: () -> Void

    @State private var phaseIdx = 0                  // 三态文案轮换下标（每态约 5s，止于末态）
    @State private var failedMsg: String?
    @State private var retrying = false
    @State private var startedAt = Date()
    @State private var firedStart = false            // scr_start 只发一次（重试不重发）
    @State private var breathe = false

    /// 三态文案（每态约 5s 轮换；术语红线：机器词族一律不用——见 PRD §术语表）
    private let phaseTexts = [L10n("Decoding JD"), L10n("Comparing item by item"), L10n("Compiling report")]

    var body: some View {
        VStack(spacing: 16) {
            Capsule().fill(PP.textLow.opacity(0.4)).frame(width: 40, height: 5).padding(.top, 10)

            if let msg = failedMsg {
                failureCard(msg)
            } else {
                // AI 初筛官头像：蓝色环 + 扫描仪意象（复用角色视觉；环呼吸 Reduce Motion 降级为静态）
                ZStack {
                    Circle()
                        .stroke(PP.blue.opacity(!reduceMotion && breathe ? 0.9 : 0.45), lineWidth: 3)
                        .frame(width: 78, height: 78)
                        .scaleEffect(!reduceMotion && breathe ? 1.05 : 1)
                        .animation(reduceMotion ? nil : .easeInOut(duration: 1.1).repeatForever(autoreverses: true), value: breathe)
                    RTRoleAvatar(role: "ai_screen", size: 64)
                }
                .onAppear { breathe = true }
                Text(phaseTexts[phaseIdx])
                    .font(PP.font(16, .semibold)).foregroundColor(PP.textHi)
                ProgressView().tint(PP.accentText)
                Text(L10n("About 20 seconds"))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.horizontal, 20)
        .padding(.bottom, 16)
        .background(PP.bg.ignoresSafeArea())
        // 三态轮换：每态约 5s（0→1→2 后停在末态等完成；Reduce Motion 同轮换——文案切换非动效）
        .task {
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 5_000_000_000)
                guard !Task.isCancelled else { return }
                if phaseIdx < phaseTexts.count - 1 { phaseIdx += 1 }
            }
        }
        .task {
            await run()
        }
    }

    // MARK: 失败卡（错误 + 重试 = 再 POST 同参 + 返回）

    private func failureCard(_ msg: String) -> some View {
        VStack(spacing: 12) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: 28)).foregroundColor(PP.red)
            Text(L10n("Rehearsal failed to complete"))
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            Text(msg)
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
            Button {
                Task {
                    retrying = true
                    failedMsg = nil
                    await run()   // 重试 = 再次 POST 同参（服务端自动重启该单）
                    retrying = false
                }
            } label: {
                PPPrimaryButton(title: L10n("Retry"), loading: retrying, height: 44)
            }
            .buttonStyle(.plain)
            Button(L10n("Return")) { onBack() }
                .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                .frame(minHeight: 44)
                .buttonStyle(.plain)
        }
    }

    // MARK: 动线（POST → scr_start → 2s 轮询 → 60s 兜底）

    private func run() async {
        startedAt = Date()
        let r: APIResult<ScreeningStatusBox> = await app.screeningStart(
            digID: source.digID, historyID: source.historyID, jdText: jdText, intent: intent)
        switch r {
        case .ok(let box):
            if box.reused == true {
                // 7 天内同 (简历, JD 归一化) → 服务端直接回完整状态视图
                app.analyticsTrack("scr_reuse", payload: ["screening_id": box.screening_id ?? ""])
            }
            fireScrStart(box.used_text_hash)
            if box.state == "reported" {
                fireScrDone(box)
                onDone(box)
            } else if box.state == "failed" {
                app.analyticsTrack("scr_fail", payload: ["error_code": box.error ?? "SCREENING_FAILED"])
                failedMsg = box.error ?? L10n("Unknown error, please try again")
            } else {
                await poll(box.screening_id)
            }
        case .fail(let e):
            app.analyticsTrack("scr_fail", payload: ["error_code": e.code])
            if e.isQuota {
                onQuota()   // QUOTA_EXCEEDED → 宿主先收 sheet 再弹情境付费墙
            } else {
                failedMsg = e.message.isEmpty ? L10n("Connection failed, please try again later") : e.message
            }
        }
    }

    /// scr_start{fingerprint(=used_text_hash 尾 8 位), jd_chars, entry}——重试只发一次
    private func fireScrStart(_ usedHash: String?) {
        guard !firedStart else { return }
        firedStart = true
        var payload: [String: Any] = ["jd_chars": jdText.count, "entry": entry]
        let fp = fingerprintHint ?? usedHash.map { String($0.suffix(8)) }
        if let fp { payload["fingerprint"] = fp }
        app.analyticsTrack("scr_start", payload: payload)
    }

    /// scr_done{elapsed_ms, hits, misses, redundant, score}
    private func fireScrDone(_ box: ScreeningStatusBox) {
        let ms = Int(Date().timeIntervalSince(startedAt) * 1000)
        var payload: [String: Any] = ["elapsed_ms": ms]
        if let c = box.report?.counts {
            if let h = c.hits { payload["hits"] = h }
            if let m = c.misses { payload["misses"] = m }
            if let r = c.redundant { payload["redundant"] = r }
        }
        if let s = box.score { payload["score"] = s }
        app.analyticsTrack("scr_done", payload: payload)
    }

    /// 2s 轮询直到 reported / failed；60s 客户端兜底转失败卡（空载荷重试语义同上）
    private func poll(_ id: String?) async {
        var netErr: String?
        for _ in 0..<30 {   // 2s × 30 = 60s
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            guard !Task.isCancelled else { return }
            let r: APIResult<ScreeningStatusBox> = await app.screeningStatus(id: id)
            if case .ok(let box) = r {
                fireScrStart(box.used_text_hash)   // 行缺 hash 时的指纹兑底（幂等）
                if box.state == "reported" {
                    fireScrDone(box)
                    onDone(box)
                    return
                }
                if box.state == "failed" {
                    app.analyticsTrack("scr_fail", payload: ["error_code": box.error ?? "SCREENING_FAILED"])
                    failedMsg = box.error ?? L10n("Unknown error, please try again")
                    return
                }
                // state=screening——继续轮询
            } else if case .fail(let e) = r {
                netErr = e.message   // 网络抖动静默继续至兜底（埋点纪律：永不阻塞主流程）
            }
        }
        app.analyticsTrack("scr_fail", payload: ["error_code": "TIMEOUT"])
        failedMsg = netErr ?? L10n("Waiting for timeout - clicking Retry will automatically restart the order")
    }
}
