// TimelineAllView.swift — 时间线二级页（v4.5 P-11）：全量事件流游标分页 + 随记详情/编辑/删除。
//
// 数据：GET /api/timeline?cursor=&limit=20（游标单调——到底尾标「都是你的记录」）；
// 随记行点击 → GET /api/captures/{id} 详情（原文 + 整理摘要 + 标签 + 「待整理」态）；
// 编辑 → CaptureRecorderView 预填（PUT）；删除 → 确认 sheet（V-4 逐字文案）→ 本地列表即时移除。
// 顶部统计条 + Pro 位置曲线（复用 GrowthView 的 PositionSparkline——档 C 允许无独立组件时跳过曲线）。
import SwiftUI

// MARK: - 时间线共享格式（GrowthView 首屏 / TimelineAllView 全量——图标/配色/相对时间同源）

enum TimelineFmt {
    static let isoFmt = ISO8601DateFormatter()

    static func icon(_ kind: String) -> String {
        switch kind {
        case "version": return "doc.text.fill"
        case "completed_interview": return "person.wave.2.fill"
        case "review_summary": return "person.3.fill"
        case "capture": return "mic.fill"
        case "delivery": return "paperplane.fill" // v4.5.0 QA2 F-B06：第六源投递预演（screenings reported）
        case "milestone": return "flag.fill"
        default: return "circle.fill"
        }
    }

    static func tint(_ kind: String) -> Color {
        switch kind {
        case "version": return PP.blue
        case "completed_interview": return PP.accent
        case "review_summary": return PP.violet
        case "capture": return PP.green
        case "delivery": return PP.red.opacity(0.85) // 投递预演 = 暖红系（与面试橙、随记绿区分——色板唯一余色）
        case "milestone": return PP.yellow
        default: return PP.textMid
        }
    }

    static func parseISO(_ s: String) -> Date? {
        if let d = isoFmt.date(from: s) { return d }
        let f = DateFormatter()
        f.dateFormat = "yyyy-MM-dd HH:mm:ss"
        f.timeZone = TimeZone(identifier: "UTC")
        f.locale = Locale(identifier: "en_US_POSIX")
        return f.date(from: s)
    }

    /// 距今天数（<0 = 未来的日期；nil = 解析失败）
    static func daysSince(_ iso: String) -> Int? {
        guard let d = parseISO(iso) else { return nil }
        return Calendar.current.dateComponents([.day],
                                                from: Calendar.current.startOfDay(for: d),
                                                to: Calendar.current.startOfDay(for: Date())).day
    }

    /// 相对时间："今天" / "昨天" / "N 天前"
    static func relTime(_ iso: String) -> String {
        guard let days = daysSince(iso) else { return L10nFormat.shortDate(iso) }
        if days <= 0 { return L10n("Today") }
        if days == 1 { return L10n("Yesterday") }
        return L10n("{0} days ago", days)
    }
}

// MARK: - 事件行卡（开始页与全量页同一行样式）

struct TimelineRowView: View {
    let e: TimelineEvent

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: TimelineFmt.icon(e.kind))
                .font(.system(size: 15)).foregroundColor(TimelineFmt.tint(e.kind))
                .frame(width: 32, height: 32)
                .background(TimelineFmt.tint(e.kind).opacity(0.13)
                    .clipShape(RoundedRectangle(cornerRadius: 9)))
            VStack(alignment: .leading, spacing: 2) {
                Text(e.title)
                    .font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                    .lineLimit(2)
                if let sub = e.sub, !sub.isEmpty {
                    Text(sub).font(PP.font(10)).foregroundColor(PP.textLow)
                }
            }
            Spacer()
            Text(TimelineFmt.relTime(e.at))
                .font(PP.font(10)).foregroundColor(PP.textLow)
        }
        .padding(10)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
    }
}

// MARK: - 时间线二级页

struct TimelineAllView: View {
    @EnvironmentObject var app: AppState

    @State private var timelineEvents: [TimelineEvent] = []
    @State private var nextCursor: String?
    @State private var loading = false
    @State private var initialLoaded = false
    @State private var today: TodayBox?
    @State private var curve: GrowthCurveBox?
    @State private var detailTarget: TimelineEvent?
    @State private var showCapture = false

    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 12) {
                statsBar

                ForEach(timelineEvents) { e in
                    if e.kind == "capture" {
                        Button {
                            detailTarget = e
                        } label: {
                            TimelineRowView(e: e)
                        }
                        .buttonStyle(.plain)
                        .frame(minHeight: 44)
                    } else {
                        TimelineRowView(e: e)
                    }
                }

                footer
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Timeline"))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await reloadAll() }
        .task {
            await reloadAll()
            await loadToday()
            if app.isPro, curve == nil {
                let r: APIResult<GrowthCurveBox> = await app.api.request("GET", "/api/growth/curve")
                if case .ok(let c) = r { curve = c }
            }
        }
        // 「接着记」CTA → 随记录音页（关闭后重拉——新条目即时上墙）
        .sheet(isPresented: $showCapture) {
            CaptureRecorderView(entry: "timeline_edit")
                .environmentObject(app)
        }
        .onChange(of: showCapture) { _, shown in
            if !shown { Task { await reloadAll() } }
        }
        // r91：随手记在合并页编辑/删除后广播 → 本页即时重拉（否则回到这里还是旧内容）。
        .onReceive(NotificationCenter.default.publisher(for: .ppCaptureChanged)) { _ in
            Task { await reloadAll() }
        }
        // 随记详情（原文 + 整理摘要 + 编辑/删除）
        .sheet(item: $detailTarget) { e in
            CaptureDetailSheet(event: e,
                               onDeleted: {
                                   timelineEvents.removeAll { $0.id == e.id }   // 本地列表即时移除
                               },
                               onEdited: {
                                   Task { await reloadAll() }
                               })
                .environmentObject(app)
        }
    }

    // MARK: 顶部统计条（累计 N 条 / 最长连胜；Pro 复用既有位置曲线组件）

    private var statsBar: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 8) {
                Text(L10n("{0} total", timelineEvents.count))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                Text(L10n("· Longest winning streak {0} days", today?.streak.count ?? 0))
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                Spacer()
                Button {
                    showCapture = true
                } label: {
                    Text(L10n("Continue to remember →"))
                        .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                        .frame(minHeight: 44)
                }
                .buttonStyle(.plain)
            }
            if app.isPro, let curve, curve.position_history.count >= 2 {
                PositionSparkline(events: curve.position_history)
                    .frame(height: 90)
            }
        }
        .modifier(PP.cardBG())
    }

    // MARK: 尾标 / 分页续拉

    @ViewBuilder
    private var footer: some View {
        if loading {
            HStack(spacing: 8) {
                ProgressView().tint(PP.accentText)
                Text(L10n("Turning the next page...")).font(PP.font(11)).foregroundColor(PP.textLow)
            }
            .padding(.vertical, 10)
            .frame(maxWidth: .infinity)
        } else if nextCursor != nil {
            Button {
                Task { await loadMore() }
            } label: {
                Text(L10n("Scroll further down ↓"))
                    .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                    .frame(minHeight: 44)
            }
            .buttonStyle(.plain)
            .task { await loadMore() }   // 滚到底自动续拉（游标单调不跳空）
        } else if !timelineEvents.isEmpty {
            Text(L10n("It's all your record"))
                .font(PP.font(11)).foregroundColor(PP.textLow)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 14)
        } else if initialLoaded {
            Text(L10n("The timeline is still empty - keep writing, the first one starts today."))
                .font(PP.font(12)).foregroundColor(PP.textLow)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 20)
        }
    }

    // MARK: 数据

    private func reloadAll() async {
        guard !loading else { return }   // 在拉取中——本次重拉忽略（下次刷新兑底）
        timelineEvents = []
        nextCursor = nil
        await loadMore()
    }

    /// GET /api/timeline?cursor=&limit=20（游标分页；cursor=nil = 从现在往回）
    private func loadMore() async {
        guard !loading else { return }
        loading = true
        defer { loading = false }
        let r = await app.timelinePage(cursor: nextCursor, limit: 20)
        switch r {
        case .ok(let box):
            timelineEvents.append(contentsOf: box.events)
            let next = box.next_cursor ?? ""
            nextCursor = next.isEmpty ? nil : next
            initialLoaded = true
        case .fail:
            initialLoaded = true   // 静默——下拉刷新重试
        }
    }

    private func loadToday() async {
        let r: APIResult<TodayBox> = await app.api.request("GET", "/api/today")
        if case .ok(let box) = r { today = box }
    }
}

// MARK: - 随记详情 sheet（原文 + 整理摘要 + 标签 + 编辑/删除）

struct CaptureDetailSheet: View {
    let event: TimelineEvent
    var onDeleted: (() -> Void)? = nil
    var onEdited: (() -> Void)? = nil

    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss
    @State private var record: CaptureRecord?
    @State private var loadErr: String?
    @State private var showEdit = false
    @State private var showConfirmDelete = false
    @State private var deleting = false

    private var organized: CaptureOrganized? {
        guard let raw = record?.organized_json, !raw.isEmpty,
              let data = raw.data(using: .utf8) else { return nil }
        return try? JSONDecoder().decode(CaptureOrganized.self, from: data)
    }

    var body: some View {
        NavigationStack {
            Group {
                if let record {
                    detailBody(record)
                } else if let loadErr {
                    VStack(spacing: 10) {
                        Text(loadErr).font(PP.font(13)).foregroundColor(PP.red)
                        Button(L10n("Retry")) { Task { await load() } }
                            .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                            .frame(minHeight: 44)
                    }
                    .padding(40)
                } else {
                    ProgressView().tint(PP.accentText).padding(.top, 80)
                }
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("This sum"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(L10n("Close")) { dismiss() } }
            }
            .task { await load() }
            // 编辑 → 随记录音页预填（isEdit + captureId 模式：提交改 PUT /api/captures/{id}）
            .sheet(isPresented: $showEdit) {
                CaptureRecorderView(entry: "timeline_edit",
                                    editCaptureID: event.id,
                                    prefillTranscript: record?.transcript_text,
                                    prefillOccurredAt: TimelineFmt.parseISO(record?.occurred_at ?? ""))
                    .environmentObject(app)
            }
            .onChange(of: showEdit) { _, shown in
                if !shown {
                    Task {
                        await load()   // 编辑后重拉详情（原文已换）
                        onEdited?()
                    }
                }
            }
            // 删除确认 sheet（V-4 逐字文案）
            .sheet(isPresented: $showConfirmDelete) { deleteConfirmSheet }
        }
            }

    // MARK: 详情主体

    private func detailBody(_ rec: CaptureRecord) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                HStack(spacing: 8) {
                    PPBadge(text: L10n("Notes"), tint: PP.green)
                    if record?.sensitive_level == "high" {
                        PPBadge(text: L10n("Visible only to yourself"), tint: PP.yellow)
                    }
                    if organized == nil {
                        PPBadge(text: L10n("To be organized"), tint: PP.textMid)
                    }
                    Spacer()
                    Text(String(rec.occurred_at.prefix(10)))
                        .font(PP.font(11)).foregroundColor(PP.textLow)
                }

                VStack(alignment: .leading, spacing: 8) {
                    Text(L10n("What you said")).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                    Text(rec.transcript_text)
                        .font(PP.font(14)).foregroundColor(PP.textHi)
                        .textSelection(.enabled)
                        .lineSpacing(3)
                }
                .modifier(PP.cardBG())

                if let org = organized {
                    VStack(alignment: .leading, spacing: 8) {
                        Text(L10n("Organized for you")).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                        if let t = org.title, !t.isEmpty {
                            Text(t).font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                        }
                        if let s = org.summary, !s.isEmpty {
                            Text(s).font(PP.font(13)).foregroundColor(PP.textMid).lineSpacing(3)
                        }
                        if let qs = org.quantifiers, !qs.isEmpty {
                            ScrollView(.horizontal, showsIndicators: false) {
                                HStack(spacing: 8) {
                                    ForEach(qs, id: \.self) { q in
                                        PPBadge(text: q, tint: PP.accentText)
                                    }
                                }
                            }
                        }
                    }
                    .modifier(PP.cardBG())
                }

                if let tags = rec.tags, !tags.isEmpty {
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 8) {
                            ForEach(tags, id: \.self) { tag in
                                PPBadge(text: tag, tint: PP.blue)
                            }
                        }
                    }
                }

                HStack(spacing: 12) {
                    Button {
                        showEdit = true
                    } label: {
                        Text(L10n("Edit"))
                            .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                            .frame(maxWidth: .infinity)
                            .frame(minHeight: 44)
                            .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 12)))
                    }
                    .buttonStyle(.plain)
                    Button {
                        showConfirmDelete = true
                    } label: {
                        Text(L10n("Delete"))
                            .font(PP.font(13, .semibold)).foregroundColor(PP.red)
                            .frame(maxWidth: .infinity)
                            .frame(minHeight: 44)
                            .background(PP.red.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 12)))
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(16)
        }
    }

    /// 删除确认 sheet（文案逐字 V-4 删号版随记版）
    private var deleteConfirmSheet: some View {
        VStack(spacing: 14) {
            Image(systemName: "trash.circle.fill")
                .font(.system(size: 36)).foregroundColor(PP.red)
            Text(L10n("After deleting this record, it will no longer appear in the timeline and will no longer be used to generate a resume. Exported files are not affected."))
                .font(PP.font(13)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
            Button {
                Task { await deleteNow() }
            } label: {
                HStack(spacing: 8) {
                    if deleting { ProgressView().tint(PP.red) }
                    Text(deleting ? L10n("Deleting…") : L10n("Delete this record"))
                        .font(PP.font(16, .semibold))
                }
                .frame(maxWidth: .infinity)
                .frame(height: 52)
                .background(PP.red.clipShape(RoundedRectangle(cornerRadius: 15, style: .continuous)))
                .foregroundColor(PP.onAccent)
            }
            .disabled(deleting)
            .buttonStyle(.plain)
            Button(L10n("Keep it first")) { showConfirmDelete = false }
                .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                .frame(minHeight: 44)
        }
        .padding(24)
        .frame(maxWidth: 460)
        .frame(maxWidth: .infinity)
        .background(PP.bg.ignoresSafeArea())
                .presentationDetents([.medium])
    }

    // MARK: 数据

    /// GET /api/captures/{id} → data=capture
    private func load() async {
        loadErr = nil
        let r: APIResult<CaptureRecord> = await app.api.request("GET", "/api/captures/\(event.id)")
        switch r {
        case .ok(let rec): record = rec
        case .fail(let e): loadErr = e.message.isEmpty ? L10n("This record cannot be retrieved temporarily") : e.message
        }
    }

    /// DELETE /api/captures/{id} → 成功：本地列表即时移除 + 关两页 sheet
    private func deleteNow() async {
        deleting = true
        defer { deleting = false }
        let r: APIResult<CaptureDeleteBox> = await app.api.request("DELETE", "/api/captures/\(event.id)")
        switch r {
        case .ok:
            onDeleted?()
            showConfirmDelete = false
            dismiss()
        case .fail(let e):
            loadErr = e.message.isEmpty ? L10n("Not deleted - try again") : e.message
            showConfirmDelete = false
        }
    }
}
