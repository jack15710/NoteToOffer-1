// CaptureTabView.swift — v5.0 W6-01（P50-18 / FR-50-51/52）：随手记 Tab。
// ①大录音按钮（3 秒开录——复用 CaptureRecorderView，B1 分段累加修复已含）
// ②今日/近期时间线（连胜/累计——TimelineAllView 能力迁入）
// ③「这一笔」详情（原话可看可导出）
// ⑤空态逐字件「时间线还空着——接着记，第一笔从今天开始。」
// v7.1 P0：merge / 旧 IntegrationWizard /「整合进简历」入口全部下线（02 §11.2 / 01 §7.2）；
//          后端 /api/merge/* 与 /api/mining/attach 保留兼容，但用户面不可达。
// 信任红线：整理闭环沿用（日上限 40 条零付费提示）；原话永远可导出（06 §1）。
import SwiftUI

struct MiningProgress: Codable {
    let new_notes: Int?; let new_chars: Int?; let need_notes: Int?; let need_chars: Int?
    let ready: Bool?; let message: String?
    // r43a（P0）：盘点改权益制——剩余次数由服务端下发（remaining>0 即随时可盘点）。
    // 旧服务端无这三个字段（nil）→ 客户端不臆造，按「可点一次试试」处理。
    let remaining: Int?; let month_limit: Int?; let month_used: Int?
}
struct MiningCard: Codable, Identifiable {
    var id: String { title + content.prefix(8) }
    let title: String; let content: String; let source: String?
}
struct MiningBox: Codable {
    let ready: Bool?; let cards: [MiningCard]?; let signals: [String]?
    let need_notes: Int?; let need_chars: Int?; let message: String?
}
struct CoachCard: Codable {
    let attention: String?; let approach: String?; let evidence_items: [String]?; let done_flags: [String: Bool]?
}
struct CoachEnvelope: Codable { let card: CoachCard? }
struct CoachGenBox: Codable {
    let generated: Bool?; let attention: String?; let approach: String?
    let evidence_items: [String]?; let reason: String?
}

struct CaptureTabView: View {
    @EnvironmentObject var app: AppState
    @State private var showCapture = false
    // r89：「这一笔」详情 sheet 与独立教练页退役——行点击/问教练统一进合并记录页。
    @State private var shareText: String?
    @State private var query = ""   // v5.0.6：随手记搜索（按原话/摘要过滤）
    @State private var captureEvents: [TimelineEvent] = []
    // v5.1 W10：盘点 + Ava 教练卡
    @State private var mining: MiningProgress?
    @State private var miningCards: [MiningCard] = []
    @State private var miningMessage: String?
    @State private var showMining = false
    @State private var coach: CoachCard?
    @State private var coachDone: [String: Bool] = [:]
    @State private var coachLoading = false
    @State private var coachTarget: TimelineEvent?
    @State private var coachLoadingID: String?
    @State private var coachError: String?

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    recordHero
                    // r59b：Brag digest 是“Brag 并入简历”的核心链路，不再放在已下线的 tools 页；
                    // 入口放回 Brag 页，30 条批量摘要 → 选 note → merge → 评审。
                    NavigationLink { BragDigestView() } label: {
                        HStack(spacing: 10) {
                            Image(systemName: "wand.and.stars")
                                .font(.system(size: 16)).foregroundColor(PP.accentText)
                                .frame(width: 36, height: 36).background(PP.accentSoft).clipShape(RoundedRectangle(cornerRadius: 10))
                            VStack(alignment: .leading, spacing: 2) {
                                Text(L10n("Merge Brag into resume")).font(.system(size: 14, weight: .semibold)).foregroundColor(PP.textHi)
                                Text(L10n("Digest 30 Brag notes → pick materials → merge into a review")).font(.system(size: 11)).foregroundColor(PP.textMid)
                            }
                            Spacer()
                            Image(systemName: "chevron.right").font(.system(size: 11)).foregroundColor(PP.textLow)
                        }
                        .padding(12).background(PP.bgCard).clipShape(RoundedRectangle(cornerRadius: 14))
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("capture.bragdigest")
                    timelineSection
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .ppKeyboardHandling()
            .navigationTitle(L10n("Journal"))
            // r45f：Tab 根没有返回；给一个明确的「返回首页」出口。
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Button {
                        ppHideKeyboard()
                        app.pendingTab = .start
                    } label: {
                        HStack(spacing: 3) {
                            Image(systemName: "chevron.left").font(.system(size: 13, weight: .semibold))
                            Text(L10n("Home")).font(PP.font(PP.bodySmSize, .semibold))
                        }
                        .foregroundColor(PP.accentText)
                    }
                    .accessibilityIdentifier("capture.home")
                }
            }
            .task {
                await loadCaptureTimeline()
                await loadMiningProgress()
                #if DEBUG
                if ProcessInfo.processInfo.environment["PP_QA_CAPTURE_SHEET"] == "1" {
                    showCapture = true
                }
                if ProcessInfo.processInfo.environment["PP_QA_CAPTURE_REFRESH"] == "1" {
                    await qaCaptureRefreshCheck()
                }
                // r93 QA：直接打开某条随手记的合并页，验证「点进去能看到原文」。
                if let eid = ProcessInfo.processInfo.environment["PP_QA_CAPTURE_EDIT"], !eid.isEmpty {
                    coachTarget = TimelineEvent(kind: "capture", id: eid, at: "", title: "", sub: nil, ref_id: nil)
                }
                #endif
            }
            .refreshable { await loadCaptureTimeline() }
            // r91：编辑/删除发生在合并页（或别的入口）时，回到列表必须重拉——
            // 旧实现只有首次 .task 和自己开的 sheet 关闭时刷新，于是"改了看不到"。
            .onAppear {
                #if DEBUG
                if ProcessInfo.processInfo.environment["PP_QA_COACH_LIST"] == "1" { return }
                #endif
                Task { await loadCaptureTimeline() }
            }
            .onReceive(NotificationCenter.default.publisher(for: .ppCaptureChanged)) { _ in
                Task { await loadCaptureTimeline() }
            }
            .fullScreenCover(isPresented: $showCapture) {
                CaptureRecorderView(entry: "capture_tab")
                    .environmentObject(app)
            }
            .onChange(of: showCapture) { _, open in
                // v5.1 walkthrough fix：记完返回要刷新时间线与盘点进度
                if !open { Task { await loadCaptureTimeline(); await loadMiningProgress() } }
            }
            .navigationDestination(item: $coachTarget) { e in
                // r89：合并记录页（该条可编辑 + 教练区直嵌）
                CaptureRecorderView(entry: "timeline", editCaptureID: e.id, prefillTranscript: nil)
                    .environmentObject(app)
            }
            .sheet(isPresented: $showMining) { miningSheet }
        }
    }

    // MARK: ① 录音入口（r89 合并页：入口缩小为一行式，记录+教练在合并页内完成）
    private var recordHero: some View {
        Button {
            showCapture = true
        } label: {
            HStack(spacing: 10) {
                ZStack {
                    Circle().fill(PP.accent.opacity(0.16)).frame(width: 44, height: 44)
                    Circle().fill(PP.accent).frame(width: 34, height: 34)
                    Image(systemName: "mic.fill").font(.system(size: 14)).foregroundColor(PP.onAccent)
                }
                VStack(alignment: .leading, spacing: 2) {
                    Text(L10n("Tell the App")).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                    Text(L10n("Memorize one stroke in ten seconds, so don’t panic when changing jobs"))
                        .font(PP.font(11)).foregroundColor(PP.textMid).lineLimit(1)
                }
                Spacer(minLength: 4)
                if captureEvents.isEmpty {
                    Text(L10n("Start today"))
                        .font(PP.font(11, .semibold)).foregroundColor(PP.accentText)
                }
                Image(systemName: "chevron.right").font(.system(size: 11)).foregroundColor(PP.textLow)
            }
            .padding(12)
            .background(PP.accent.opacity(0.08).clipShape(RoundedRectangle(cornerRadius: 14)))
            .overlay(RoundedRectangle(cornerRadius: 14).stroke(PP.accent.opacity(0.35), lineWidth: 1.2))
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("capture.record.hero")
    }

    // MARK: ② 时间线（连胜/累计 + 事件卡；点卡=③这一笔详情）
    private var timelineSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(L10n("Recent records")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
                Spacer()
                if captureTotal > 0 {
                    Text(L10n("{0} total", captureTotal)).font(PP.font(13)).foregroundColor(PP.textLow)
                }
            }
            miningStrip
            if !captureEvents.isEmpty {
                HStack(spacing: 8) {
                    Image(systemName: "magnifyingglass")
                        .font(.system(size: 12)).foregroundColor(PP.textLow)
                    TextField(L10n("Search a record (original/abstract)"), text: $query)
                        .font(PP.font(13)).foregroundColor(PP.textHi)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    if !query.isEmpty {
                        Button { query = "" } label: {
                            Image(systemName: "xmark.circle.fill")
                                .font(.system(size: 13)).foregroundColor(PP.textLow)
                        }
                        .buttonStyle(.plain)
                    }
                }
                .padding(.horizontal, 10).padding(.vertical, 9)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 9)))
            }
            // r44b：时间线为空时给引导卡（原来下面一大块空白）。
            if captureEvents.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    Text(L10n("The timeline is still empty - keep writing, the first one starts today."))
                        .font(PP.font(PP.bodySmSize, .semibold)).foregroundColor(PP.textHi)
                    Text(L10n("Tap “Tell the App” above: 10 seconds of talking is enough for the first entry."))
                        .font(PP.font(PP.metaSize)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(12)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: PP.radiusTile)))
            }
            ForEach(filteredTimeline.prefix(20)) { e in
                HStack(spacing: 8) {
                    NavigationLink {
                        CaptureRecorderView(entry: "timeline", editCaptureID: e.id, prefillTranscript: nil)
                            .environmentObject(app)
                    } label: {
                        HStack(spacing: 9) {
                            Image(systemName: e.kind == "capture" ? "pencil.line" : "sparkles")
                                .font(.system(size: 13)).foregroundColor(PP.accentText)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(e.title).font(PP.font(13, .semibold)).foregroundColor(PP.textHi).lineLimit(1)
                                if (e.sub ?? "").isEmpty == false {
                                    Text(e.sub ?? "").font(PP.font(13)).foregroundColor(PP.textLow).lineLimit(1)
                                }
                            }
                            Spacer(minLength: 4)
                            Text(String(e.at.prefix(10))).font(PP.font(11)).foregroundColor(PP.textLow)
                        }
                        .padding(.horizontal, 10).padding(.vertical, 9)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    // r89 三态：问教练（未问，点击直接生成并进入合并页）/转圈/已问过教练（置灰，点击=进合并页）
                    if e.has_coach == true {
                        NavigationLink {
                            CaptureRecorderView(entry: "timeline", editCaptureID: e.id, prefillTranscript: nil)
                                .environmentObject(app)
                        } label: {
                            HStack(spacing: 4) {
                                Image(systemName: "sparkles").font(.system(size: 11, weight: .semibold))
                                Text(L10n("Coach asked"))
                                    .font(PP.font(10, .semibold))
                            }
                            .foregroundColor(PP.textLow)
                            .padding(.horizontal, 8).frame(minHeight: 34)
                            .background(PP.bgCard.clipShape(Capsule()))
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("coach.asked.row.\(e.id)")
                    } else {
                        Button {
                            Task { await askCoach(e) }
                        } label: {
                            HStack(spacing: 4) {
                                if coachLoadingID == e.id {
                                    ProgressView().controlSize(.mini)
                                } else {
                                    Image(systemName: "sparkles").font(.system(size: 11, weight: .semibold))
                                }
                                Text(L10n("Ask coach"))
                                    .font(PP.font(10, .semibold))
                            }
                            .foregroundColor(PP.accentText)
                            .padding(.horizontal, 8).frame(minHeight: 34)
                            .background(PP.accentSoft.clipShape(Capsule()))
                        }
                        .buttonStyle(.plain)
                        .disabled(coachLoadingID != nil)
                        .accessibilityIdentifier("coach.ask.row.\(e.id)")
                    }
                }
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
            }
        }
        .modifier(PP.cardBG())
    }

    @MainActor
    private func askCoach(_ e: TimelineEvent) async {
        guard coachLoadingID == nil else { return }
        coachLoadingID = e.id
        coachError = nil
        // r89：走 /api/brag/{id}/coach（无相关闸；扣 1 次 coach 权益），成功后行按钮翻「已问过教练」。
        let r = await BragCoachAPI.shared.ask(noteID: e.id)
        coachLoadingID = nil
        switch r {
        case .ok:
            if let i = captureEvents.firstIndex(where: { $0.id == e.id }) {
                captureEvents[i] = TimelineEvent(kind: e.kind, id: e.id, at: e.at,
                                                 title: e.title, sub: e.sub, ref_id: e.ref_id, has_coach: true)
            }
            coachTarget = e
        case .fail(let err):
            coachError = err.message
        }
    }

    // MARK: - r91 QA：随手记「保存→列表可见」「编辑→新文案」「删除→消失」自检
    // PP_QA_CAPTURE_REFRESH=1 时启动跑一遍，结果用 NSLog 输出 PP_R91_CAPTURE_QA 前缀。
    #if DEBUG
    private func qaCaptureRefreshCheck() async {
        let tag = "PP_R91_CAPTURE_QA"
        let t1 = "r91 QA 新建 \(Int(Date().timeIntervalSince1970))"
        let t2 = t1 + " · 已编辑"

        NSLog("\(tag) STEP=create")
        let created: APIResult<CaptureSaveBox> = await app.api.request(
            "POST", "/api/captures", body: ["transcript_text": t1])
        guard case .ok(let box) = created else { NSLog("\(tag) RESULT=FAIL_CREATE"); return }
        let id = box.capture.id
        NotificationCenter.default.post(name: .ppCaptureChanged, object: id)
        await loadCaptureTimeline()
        let afterCreate = captureEvents.map(\.title)
        let visible = afterCreate.contains { $0.hasPrefix(t1) }
        NSLog("\(tag) STEP=list_after_create VISIBLE=\(visible) COUNT=\(afterCreate.count)")

        NSLog("\(tag) STEP=edit")
        let edited: APIResult<CaptureRecord> = await app.api.request(
            "PUT", "/api/captures/\(id)", body: ["transcript_text": t2])
        let editOK: Bool
        if case .ok = edited { editOK = true } else { editOK = false }
        NotificationCenter.default.post(name: .ppCaptureChanged, object: id)
        await loadCaptureTimeline()
        let showsNew = captureEvents.map(\.title).contains { $0.hasPrefix(t2) }
        NSLog("\(tag) STEP=list_after_edit EDIT_OK=\(editOK) SHOWS_NEW=\(showsNew)")

        NSLog("\(tag) STEP=delete")
        let deleted: APIResult<CaptureDeleteBox> = await app.api.request("DELETE", "/api/captures/\(id)")
        let delOK: Bool
        if case .ok = deleted { delOK = true } else { delOK = false }
        NotificationCenter.default.post(name: .ppCaptureChanged, object: id)
        await loadCaptureTimeline()
        let gone = !captureEvents.map(\.title).contains { $0.hasPrefix(t1) || $0.hasPrefix(t2) }
        NSLog("\(tag) STEP=list_after_delete DEL_OK=\(delOK) GONE=\(gone) COUNT=\(captureEvents.count)")

        NSLog("\(tag) RESULT=\(visible && editOK && showsNew && delOK && gone ? "PASS" : "FAIL")")
    }
    #endif

    private func loadCaptureTimeline() async {
        #if DEBUG
        if ProcessInfo.processInfo.environment["PP_QA_COACH_LIST"] == "1" {
            captureEvents = [
                TimelineEvent(kind: "capture", id: "qa-coach-note-1",
                              at: "2026-11-24T09:00:00Z",
                              title: "Q3 payments migration",
                              sub: "Led checkout migration to Go microservices; p95 420→260ms, failed captures -38%.",
                              ref_id: nil),
                TimelineEvent(kind: "capture", id: "qa-coach-note-2",
                              at: "2026-11-22T15:30:00Z",
                              title: "Mentored two engineers",
                              sub: "On-call ownership, incident review facilitation and rollout runbook.",
                              ref_id: nil),
            ]
            return
        }
        #endif
        if case .ok(let box) = await app.captureTimeline(limit: 20) {
            captureEvents = (box.events).filter { $0.kind == "capture" }
        }
    }

    private var captureTotal: Int { captureEvents.count }

    /// v5.0.6：随手记搜索（空关键词=全部；标题/摘要/日期命中）
    private var filteredTimeline: [TimelineEvent] {
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !q.isEmpty else { return captureEvents }
        return captureEvents.filter { e in
            e.title.localizedCaseInsensitiveContains(q)
                || (e.sub ?? "").localizedCaseInsensitiveContains(q)
                || e.at.localizedCaseInsensitiveContains(q)
        }
    }

    // MARK: v5.1 盘点 / 教练 API
    // r43a（P0）：盘点不再用「再记 N 条 / N 字」门槛文案——权益制：本月剩余 N 次，随时可盘点。
    // 服务端 message 只在无法判定剩余次数时兜底（旧服务端），不再作为主文案。
    private var miningStrip: some View {
        Group {
            if let m = mining {
                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 8) {
                        Text(miningQuotaLine(m))
                            .font(PP.font(13)).foregroundColor(PP.textLow)
                            .fixedSize(horizontal: false, vertical: true)
                        Spacer(minLength: 0)
                        Button { runMining() } label: {
                            Text(L10n("Inventory"))
                                .font(PP.font(13, .semibold))
                                .foregroundColor(canRunMining ? PP.accentText : PP.textLow)
                        }
                        .buttonStyle(.plain)
                        .disabled(!canRunMining)
                        .accessibilityIdentifier("ledger.mining.run")
                    }
                    if let msg = miningMessage {
                        Text(msg).font(PP.font(13)).foregroundColor(PP.yellow)
                    }
                }
                .padding(.bottom, 2)
            }
        }
    }

    /// remaining>0（或旧服务端无该字段）→ 可点；明确 0 次才禁用。
    private var canRunMining: Bool {
        (mining?.remaining ?? 1) > 0
    }

    /// 「本月剩余 N 次，随时可盘点」——数字只读服务端；无该字段时不编造。
    private func miningQuotaLine(_ m: MiningProgress) -> String {
        guard let remaining = m.remaining else {
            return L10n("Inventory · Tap to run")
        }
        if remaining > 0 {
            return L10n("Inventory: {0} left this month - run it anytime", remaining)
        }
        return L10n("This month's inventory runs are used up · Resets on the 1st")
    }

    private func loadMiningProgress() async {
        let r: APIResult<MiningProgress> = await app.api.request("GET", "/api/mining/progress")
        if case .ok(let b) = r { mining = b }
    }

    private func runMining() {
        Task { @MainActor in
            let r: APIResult<MiningBox> = await app.api.request("POST", "/api/mining/run", body: [:])
            switch r {
            case .ok(let b):
                if b.ready == true, let cards = b.cards, !cards.isEmpty {
                    miningCards = cards
                    showMining = true
                    miningMessage = nil
                } else {
                    // r43a：不再是「再记 N 条」——按服务端给的原因展示（额度用尽/暂不可用）。
                    miningMessage = (b.message?.isEmpty == false)
                        ? b.message
                        : L10n("Inventory isn't ready yet - try again in a moment")
                }
                await loadMiningProgress()
            case .fail(let e):
                miningMessage = e.message
            }
        }
    }

    private var miningSheet: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    Text(L10n("Inventory results (free to view only)")).font(PP.font(16, .bold)).foregroundColor(PP.textHi)
                    Text(L10n("The sorting results are available for free; copying/exporting requires a subscription. The original text export of your notes will not be affected."))
                        .font(PP.font(13)).foregroundColor(PP.textLow)
                    ForEach(miningCards) { c in
                        VStack(alignment: .leading, spacing: 4) {
                            Text(c.title).font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                            Text(c.content).font(PP.font(13)).foregroundColor(PP.textMid)
                        }
                        .padding(10).frame(maxWidth: .infinity, alignment: .leading)
                        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 10)))
                    }
                    Button { showMining = false } label: {
                        Text(L10n("Got it")).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                            .frame(maxWidth: .infinity, minHeight: 44)
                            .background(PP.accent.clipShape(RoundedRectangle(cornerRadius: 12)))
                    }
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .toolbar { ToolbarItem(placement: .topBarLeading) { Button(L10n("Close")) { showMining = false } } }
        }
    }

}
