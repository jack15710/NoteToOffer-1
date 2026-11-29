// StudentHomeView.swift — 学生模式首页（唯一主 CTA + 学期时间轴 + streak + readiness + 学校活动）。
//
// 纪律：主 CTA 只允许一个（next_action 服务端已算好优先级）；其余入口都是次级导航。
// 下拉刷新：GET /api/student/home（PROFILE_MISSING → 先完成学生资料）。
import SwiftUI

struct StudentHomeView: View {
    @EnvironmentObject var app: AppState
    @StateObject private var student = StudentAPI.shared

    @State private var home: StudentHome?
    @State private var loading = true
    @State private var errorText: String?
    @State private var needOnboarding = false
    @State private var toast: String?

    // 导航（本 Tab 自己的栈）
    @State private var goDirections = false
    @State private var goBrag = false
    @State private var goResume = false
    @State private var goRecord = false
    @State private var goPath = false
    @State private var goApply = false
    @State private var goStudentReview = false
    @State private var showUpgrade = false

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    greetingHeader

                    if loading && home == nil {
                        HStack(spacing: 10) {
                            ProgressView().tint(PP.accentText)
                            Text(L10n("Preparing today's student home…")).font(PP.font(13)).foregroundColor(PP.textMid)
                        }
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 36)
                    } else if needOnboarding {
                        // r126：学生模式简化为「粘贴/导入简历 → 评审」；不再要求填写学生档案。
                        reviewWithoutProfilePrompt
                    } else if let home {
                        primaryCTA(home)
                        studentReviewCard
                        timelineSection(home)
                        if let cl = home.apply, cl.total > 0 { applySection(cl) }
                        streakSection(home)
                        readinessSection(home)
                        if !home.schoolActivities.isEmpty {
                            schoolActivitiesSection(home)
                        }
                        moreSection
                    } else {
                        offlineCard
                    }

                    if let errorText {
                        StudentInlineError(text: errorText)
                    }
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("Student mode"))
            .navigationBarTitleDisplayMode(.inline)
            // r43a（P1）：学生首页也要有回程入口——右上角「职场 / 学生」切换（与职场首页同一组件）。
            // 不改变本页布局，只加一个 toolbar item。
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) { ModeSwitchMenu(style: .toolbar) }
            }
            .refreshable { await load() }
            .task { await load() }
            // 从其它 Tab 回来时刷新（记完 brag / 存完简历后主 CTA 要变）
            .onAppear {
                if home != nil { Task { await load() } }
            }
            // v6.1 fix：模式门/onboarding 结束后档案变化 → 重新拉 Home（否则停在 409 空态）
            .onChange(of: app.studentProfile?.accountID) { _, _ in
                Task { await load() }
            }
            .navigationDestination(isPresented: $goDirections) {
                StudentDirectionsView(onSelected: {
                    Task { await load() }   // 选中方向后回 Home 立刻看到新 CTA
                })
            }
            .navigationDestination(isPresented: $goBrag) { StudentBragView(embedded: true) }
            // r126：学生档案页已删除；旧「学生简历」保留为深链入口。
            .navigationDestination(isPresented: $goResume) { StudentResumeView(embedded: true) }
            // r126：Career Record 从「我的」迁到学生首页更多入口，避免功能入口丢失。
            .navigationDestination(isPresented: $goRecord) { StudentRecordView() }
            .navigationDestination(isPresented: $goPath) { StudentPathView() }
            .navigationDestination(isPresented: $goApply) { StudentApplyView() }
            .navigationDestination(isPresented: $goStudentReview) {
                // r126：学生评审不再依赖学生档案；目标岗位由方向门禁在评审页里确认。
                ReviewFlowV71View(service: .student)
            }
            .sheet(isPresented: $showUpgrade) { StudentUpgradeView() }
            .studentToast($toast)
        }
            }

    // MARK: 顶部问候

    private var greetingHeader: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(displayGreeting)
                .font(PP.font(20, .bold)).foregroundColor(PP.textHi)
                .fixedSize(horizontal: false, vertical: true)
            Text(home?.weekLine.isEmpty == false ? (home?.weekLine ?? "") : fallbackWeekLine)
                .font(PP.font(12)).foregroundColor(PP.textLow)
                .fixedSize(horizontal: false, vertical: true)
            if let p = app.studentProfile, p.isOnboarded {
                HStack(spacing: 6) {
                    PPBadge(text: p.major, tint: PP.accentText)
                    PPBadge(text: p.graduationDisplay, tint: PP.textMid)
                }
                .padding(.top, 2)
            }
        }
    }

    private var displayGreeting: String {
        if let g = home?.greeting, !g.isEmpty { return g }
        let h = Calendar.current.component(.hour, from: Date())
        switch h {
        case 5..<11: return L10n("Good morning — 10 seconds to log one.")
        case 11..<13: return L10n("Good afternoon — log one while you're here.")
        case 13..<18: return L10n("Good afternoon — log one today.")
        default: return L10n("Good evening — 10 seconds to log one.")
        }
    }

    private var fallbackWeekLine: String {
        let h = Calendar.current.component(.hour, from: Date())
        return h < 18 ? L10n("No need to finish it all — take the smallest step first.") : L10n("One entry today, material for tomorrow.")
    }

    // MARK: 唯一主 CTA

    private func primaryCTA(_ home: StudentHome) -> some View {
        let action = home.primaryAction
        return StudentPrimaryCTACard(
            title: action.title,
            detail: action.body,
            cta: action.ctaText,
            busy: false
        ) {
            route(action)
        }
    }

    private func route(_ action: StudentNextAction) {
        switch action.actionKind {
        case .findDirection: goDirections = true
        case .recordBrag: goBrag = true
        case .buildResume: goResume = true
        case .practiceInterview: app.pendingTab = .interview   // 跨 Tab 一律切 Tab（A0 铁律 5）
        case .applyChecklist: goPath = true
        case .unknown:
            if action.deepLink.contains("resume") { goResume = true }
            else if action.deepLink.contains("brag") { goBrag = true }
            else if action.deepLink.contains("interview") { app.pendingTab = .interview }
            else if action.deepLink.contains("apply") { goApply = true }
            else { goDirections = true }
        }
    }

    // MARK: 学期时间轴（3 节点；school 来源不同色）

    private func timelineSection(_ home: StudentHome) -> some View {
        StudentCard(title: L10n("Semester timeline"), kicker: "SEMESTER") {
            if home.timeline.isEmpty {
                Text("还差一次 onboarding——填上毕业年份就能生成学期路径。")
                    .font(PP.font(12)).foregroundColor(PP.textLow)
            } else {
                let nodes = Array(home.timeline.prefix(3))
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(nodes.indices, id: \.self) { idx in
                        let node = nodes[idx]
                        HStack(alignment: .top, spacing: 10) {
                            VStack(spacing: 0) {
                                Circle()
                                    .fill(node.isSchoolSource ? PP.violet : (node.isActive ? PP.accent : PP.textLow))
                                    .frame(width: 9, height: 9)
                                    .padding(.top, 5)
                                if idx < nodes.count - 1 {
                                    Rectangle()
                                        .fill(PP.bgCardHi)
                                        .frame(width: 1.5, height: 42)
                                }
                            }
                            VStack(alignment: .leading, spacing: 3) {
                                HStack(spacing: 6) {
                                    Text(node.window.isEmpty ? node.semesterText : node.window)
                                        .font(PP.font(10, .semibold))
                                        .foregroundColor(node.isSchoolSource ? PP.violet : PP.textLow)
                                    if node.isActive {
                                        PPBadge(text: "进行中", tint: PP.accentText)
                                    }
                                    if node.isSchoolSource {
                                        PPBadge(text: L10n("School activities"), tint: PP.violet)
                                    }
                                }
                                Text(node.title)
                                    .font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                                    .fixedSize(horizontal: false, vertical: true)
                                if !node.detail.isEmpty {
                                    Text(node.detail)
                                        .font(PP.font(11)).foregroundColor(PP.textMid)
                                        .fixedSize(horizontal: false, vertical: true)
                                }
                                if !node.deadline.isEmpty {
                                    Text("窗口：\(node.deadline)")
                                        .font(PP.font(10)).foregroundColor(PP.textLow)
                                }
                            }
                            Spacer(minLength: 0)
                        }
                        .padding(.bottom, idx < nodes.count - 1 ? 2 : 0)
                    }
                }
            }
        }
    }

    // MARK: Brag streak

    private func streakSection(_ home: StudentHome) -> some View {
        StudentCard {
            HStack(spacing: 12) {
                ZStack {
                    Circle().fill(PP.accentSoft).frame(width: 46, height: 46)
                    Image(systemName: "flame.fill")
                        .font(.system(size: 20))
                        .foregroundColor(PP.accentText)
                }
                VStack(alignment: .leading, spacing: 3) {
                    Text(home.streakDays > 0 ? "连续记录 \(home.streakDays) 天" : "还没有开始记录")
                        .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                    Text(home.streakDays > 0
                         ? "本周 \(home.weekCount) 条 · 今天再记一条就续上"
                         : "第一条 10 秒就够——课程项目、社团、比赛都行")
                        .font(PP.font(11)).foregroundColor(PP.textMid)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer()
                Button { goBrag = true } label: {
                    StudentSecondaryButton(title: "记一条", icon: "plus")
                }
                .buttonStyle(.plain)
            }
        }
    }

    // MARK: Readiness 三行

    private func readinessSection(_ home: StudentHome) -> some View {
        let r = home.readinessValue
        return StudentCard(title: L10n("Readiness"), kicker: "READINESS") {
            VStack(spacing: 9) {
                StudentReadinessRow(title: L10n("Primary direction"),
                                    value: r.directionSelected
                                        ? (app.studentProfile?.targetDirection.isEmpty == false
                                            ? (app.studentProfile?.targetDirection ?? L10n("Selected"))
                                            : L10n("Selected"))
                                        : L10n("Not selected"),
                                    done: r.directionSelected)
                StudentReadinessRow(title: L10n("Student resume"),
                                    value: r.resumeComplete ? L10n("Generated") : (r.bragCount > 0 ? L10n("To generate") : L10n("Log evidence first")),
                                    done: r.resumeComplete)
                StudentReadinessRow(title: L10n("Mock interview"),
                                    value: r.interviewCount > 0 ? "\(r.interviewCount) 场" : L10n("Not started"),
                                    done: r.interviewCount > 0)
            }
        }
    }

    // MARK: 学校活动（空则整卡隐藏）

    private func schoolActivitiesSection(_ home: StudentHome) -> some View {
        StudentCard(title: L10n("School activities"), kicker: "ON CAMPUS") {
            VStack(alignment: .leading, spacing: 10) {
                ForEach(home.schoolActivities) { act in
                    VStack(alignment: .leading, spacing: 5) {
                        HStack(spacing: 6) {
                            Text(act.title)
                                .font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                                .fixedSize(horizontal: false, vertical: true)
                            Spacer()
                            if !act.deadline.isEmpty {
                                PPBadge(text: StudentFmt.shortDate(act.deadline), tint: PP.yellow)
                            }
                        }
                        if !act.evidenceToCapture.isEmpty {
                            Text(L10n("Suggested entries:") + act.evidenceToCapture.joined(separator: " · "))
                                .font(PP.font(11)).foregroundColor(PP.textMid)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    .padding(10)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous)))
                }
                Button { goBrag = true } label: {
                    StudentSecondaryButton(title: "活动结束记一条", icon: "pencil.line", tint: PP.violet)
                }
                .buttonStyle(.plain)
            }
        }
    }

    // MARK: 更多入口（次级导航，不是主 CTA）

    /// r38：学生评审入口（复用 ReviewFlowV71View 的学生服务；不改旧学生简历 builder）。
    /// TODO(r39)：学生圆桌后端目前只有 ROUNDTABLE_STUDENT 槽位/Admin，尚无独立 endpoint；暂不做入口。
    private var studentReviewCard: some View {
        Button { goStudentReview = true } label: {
            VStack(alignment: .leading, spacing: 6) {
                HStack(spacing: 8) {
                    Image(systemName: "doc.text.magnifyingglass")
                        .font(.system(size: 16, weight: .semibold))
                        .foregroundColor(PP.accentText)
                    Text(L10n("AI student resume review"))
                        .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                    Spacer()
                    Image(systemName: "chevron.right")
                        .font(.system(size: 11, weight: .semibold)).foregroundColor(PP.textLow)
                }
                Text(L10n("Upload a Chinese/English resume · AI review report · confirm edits · English final resume"))
                    .font(PP.font(11)).foregroundColor(PP.textMid)
                Text(L10n("Student credits are separate and don't affect normal reviews"))
                    .font(PP.font(10, .semibold)).foregroundColor(PP.accentText)
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous)))
            .overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).stroke(PP.hairline, lineWidth: 1))
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("student.review.entry")
    }

    private var moreSection: some View {
        VStack(spacing: 8) {
            navRow(icon: "safari.fill", tint: PP.accentText,
                   title: "看看专业常见方向", sub: L10n("4 directions · major presets only when campus data is thin")) { goDirections = true }
            navRow(icon: "map.fill", tint: PP.violet,
                   title: L10n("Semester path"), sub: L10n("Actions / evidence / deadlines by year")) { goPath = true }
            navRow(icon: "bolt.fill", tint: PP.accentText,
                   title: L10n("Upgrade to season pass"), sub: L10n("Season / annual / interview pack (prices come from config)")) { showUpgrade = true }
            navRow(icon: "paperplane.fill", tint: PP.yellow,
                   title: L10n("Application board"), sub: "选岗 → 定制简历 → 投递 → 跟进（只记录，不代投）") { goApply = true }
            navRow(icon: "doc.text.fill", tint: PP.green,
                   title: L10n("Student resume"), sub: L10n("Education first — no internship is fine")) { goResume = true }
            navRow(icon: "books.vertical.fill", tint: PP.blue,
                   title: L10n("Career Record (export / share / delete)"), sub: L10n("Your record belongs to you")) { goRecord = true }
        }
    }

    // MARK: 投递季进度（有岗位才显示）

    private func applySection(_ cl: StudentApplyChecklist) -> some View {
        Button { goApply = true } label: {
            VStack(alignment: .leading, spacing: 8) {
                HStack {
                    Text(L10n("Season pass")).font(PP.font(10, .bold)).foregroundColor(PP.textLow).tracking(1.2)
                    Spacer()
                    Text("\(cl.doneCount)/\(cl.items.count)").font(PP.font(10)).foregroundColor(PP.textLow)
                }
                HStack(spacing: 12) {
                    summaryNum("\(cl.total)", L10n("Role"))
                    summaryNum("\(cl.applied)", L10n("Applied"))
                    summaryNum("\(cl.interviewing)", "面试")
                    summaryNum("\(cl.offers)", "Offer")
                    Spacer()
                    Image(systemName: "chevron.right").font(.system(size: 11)).foregroundColor(PP.textLow)
                }
                Text(cl.nextHint).font(PP.font(11)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.bgCard.clipShape(PP.cardShape))
        }
        .buttonStyle(.plain)
    }

    private func summaryNum(_ v: String, _ l: String) -> some View {
        VStack(spacing: 1) {
            Text(v).font(PP.font(17, .bold)).foregroundColor(PP.accentText)
            Text(l).font(PP.font(9.5)).foregroundColor(PP.textLow)
        }
    }

    private func navRow(icon: String, tint: Color, title: String, sub: String,
                        action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 11) {
                Image(systemName: icon)
                    .font(.system(size: 15)).foregroundColor(tint)
                    .frame(width: 34, height: 34)
                    .background(tint.opacity(0.12).clipShape(RoundedRectangle(cornerRadius: 9, style: .continuous)))
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).font(PP.font(13, .semibold)).foregroundColor(PP.textHi)
                    Text(sub).font(PP.font(10)).foregroundColor(PP.textLow)
                }
                Spacer()
                Image(systemName: "chevron.right").font(.system(size: 11)).foregroundColor(PP.textLow)
            }
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 13, style: .continuous)))
        }
        .buttonStyle(.plain)
    }

    // MARK: 空态

    /// r126：不再收集学生档案——没有档案也直接进评审（粘贴/导入简历）。
    private var reviewWithoutProfilePrompt: some View {
        StudentCard {
            StudentEmptyState(icon: "doc.text.magnifyingglass",
                              title: L10n("Paste your resume to start the review"),
                              message: L10n("Student mode no longer asks for a student profile. Paste or import your resume, then run the review."))
            Button { goStudentReview = true } label: {
                PPPrimaryButton(title: L10n("Paste resume & start review"), height: 46)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("student.review.noProfile")
        }
    }

    private var offlineCard: some View {
        StudentCard {
            StudentEmptyState(icon: "wifi.exclamationmark",
                              title: L10n("Student home is temporarily unavailable"),
                              message: L10n("Check your network or backend address, then pull to refresh. Your entries are safe."))
            Button { Task { await load() } } label: {
                StudentSecondaryButton(title: "重试", icon: "arrow.clockwise")
            }
            .buttonStyle(.plain)
        }
    }

    // MARK: 数据

    private func load() async {
        loading = true
        defer { loading = false }
        let r = await student.home()
        switch r {
        case .ok(let box):
            home = box
            errorText = nil
            needOnboarding = false
        case .fail(let e):
            if e.code == "PROFILE_MISSING" {
                needOnboarding = true
                errorText = nil
            } else {
                errorText = e.message
            }
        }
    }
}

extension StudentTimelineNode {
    /// timeline 节点没有 semester 字段（milestone 才有）；这里给时间轴一个兜底展示
    var semesterText: String { window.isEmpty ? (deadline.isEmpty ? L10n("Semester window") : deadline) : window }
}
