// NewDirectionView.swift — v4.5 D2-4（P-23）：新建求职方向页。
//
// 「生」拍（02 §3.3）：不用重新评审——基于已沉淀的全部经历直接生成这个方向的简历。
// 流程：role_family 三 chip 单选 → 方向名（随 chip 切默认建议名）→ 可选 JD 粘贴 →
// 「生成第一版」POST /api/directions → data{direction{id}, job_id, state:"running"} →
// 轮询 GET /api/directions 直到该方向 latest_history_id 非空（2s × 30 上限）→
// 栈内替换到 VersionDetailView（最新版全文）。
// 配额墙：免费第 2 个方向 → 服务端 DIRECTION_QUOTA → PaywallContext(reason: .directionQuota)。
// 预填：深链 pendingResumeRoute = .newDirection(roleFamily, titleHint)（雷达/承接入口传入）。
import SwiftUI

struct NewDirectionView: View {
    @EnvironmentObject var app: AppState
    @Environment(\.showPaywall) var showPaywall

    // v4.5 D2-4：三族 chip（qbank 词表对齐；缺省产品经理——与服务端 Create 的缺省同源）
    @State private var roleFamily: String = "product-manager"
    @State private var title: String = ""
    @State private var jdText: String = ""
    @State private var busy = false
    @State private var error: APIError?
    // 生成中态（POST 成功后等待第一版落库——等待页文案逐字 V-5 语境）
    @State private var generatingID: String?
    // 生成完成 → 栈内替换到版本详情（historyID 包装：navigationDestination(item:) 需 Identifiable）
    @State private var goVersion: HistoryIDBox?
    // chip 切换前一个建议名（用于「未手改时随 chip 换默认名」判定）
    @State private var lastSuggest = ""

    /// 建议 = 随 chip 切换的默认方向名（用户手改过即保留用户输入）
    private static func suggestTitle(_ family: String) -> String {
        switch family {
        case "data-analyst": return L10n("Data analyst")
        case "java-backend": return L10n("Java backend engineer")
        default: return L10n("Product manager")
        }
    }

    init(roleFamilyHint: String = "", titleHint: String? = nil) {
        // 深链预填（雷达/承接入口）：合法族三选一才生效；titleHint 直达输入框
        let family = RoleFamily.names[roleFamilyHint] != nil ? roleFamilyHint : "product-manager"
        _roleFamily = State(initialValue: family)
        _lastSuggest = State(initialValue: Self.suggestTitle(family))
        if let hint = titleHint, !hint.isEmpty {
            _title = State(initialValue: hint)
        } else {
            _title = State(initialValue: Self.suggestTitle(family))
        }
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if generatingID != nil {
                    generatingCard
                } else {
                    if let error { PPErrorBanner(error: error) { } }
                    familyChips
                    titleField
                    explainCard   // V-5 逐字说明卡
                    jdField
                    ctaCard
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .ppKeyboardHandling()
        .navigationTitle(L10n("Create a new job search direction"))
        .navigationBarTitleDisplayMode(.inline)
        .navigationDestination(item: $goVersion) { box in
            VersionDetailView(historyID: box.id, directionID: generatingID)
        }
    }

    // MARK: 三族 chip（单选；切换时未手改则换默认建议名）

    private var familyChips: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(L10n("Direction family")).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
            HStack(spacing: 8) {
                ForEach(Array(RoleFamily.names.keys.sorted()), id: \.self) { key in
                    familyChip(key)
                }
            }
        }
        .modifier(PP.cardBG())
    }

    private func familyChip(_ key: String) -> some View {
        Button {
            guard roleFamily != key else { return }
            // 未手改（title 仍是上一族建议名/空）→ 随 chip 换默认建议名
            if title.isEmpty || title == lastSuggest {
                title = Self.suggestTitle(key)
            }
            roleFamily = key
            lastSuggest = Self.suggestTitle(key)
        } label: {
            Text(RoleFamily.name(key))
                .font(PP.font(13, .semibold))
                .foregroundColor(roleFamily == key ? PP.onAccent : PP.textMid)
                .frame(maxWidth: .infinity)
                .frame(minHeight: 44)   // 触达区 ≥44pt
                .background(roleFamily == key ? PP.accent : PP.bgCardHi)
                .clipShape(Capsule())
        }
        .buttonStyle(.plain)
    }

    // MARK: 方向名

    private var titleField: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(L10n("Direction name")).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
            TextField(L10n("Such as: data analyst"), text: $title)
                .font(PP.font(14))
                .padding(12)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
        }
        .modifier(PP.cardBG())
    }

    // MARK: V-5 逐字说明卡

    private var explainCard: some View {
        Text(L10n("No need to re-evaluate - directly generate a resume in this direction based on all your accumulated experience."))
            .font(PP.font(13)).foregroundColor(PP.textMid)
            .fixedSize(horizontal: false, vertical: true)
            .frame(maxWidth: .infinity, alignment: .leading)
            .modifier(PP.cardBG())
    }

    // MARK: 可选 JD

    private var jdField: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(L10n("Have a target JD? Stick it up for a closer fit (optional)")).font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
            TextEditor(text: $jdText).scrollContentBackground(.hidden).foregroundColor(PP.textHi)
                .font(PP.font(13))
                .frame(minHeight: 110)
                .scrollContentBackground(.hidden)
                .padding(9)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
            Text(L10n("If JD is posted, this version will align the wording and emphasis according to it; leave it blank and generate it according to the direction."))
                .font(PP.font(11)).foregroundColor(PP.textLow)
        }
        .modifier(PP.cardBG())
    }

    // MARK: 主 CTA（生成第一版）

    private var ctaCard: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button {
                Task { await generate() }
            } label: {
                PPPrimaryButton(title: L10n("Generate first version"), loading: busy, height: 48)
            }
            .disabled(busy || title.trimmingCharacters(in: .whitespaces).isEmpty)
            .buttonStyle(.plain)
            Text(L10n("Takes about 1 minute to publish - you can leave this page while you wait and come back to it again."))
                .font(PP.font(11)).foregroundColor(PP.textLow)
        }
    }

    // MARK: 生成中态（等待页——POST 已受理，等第一版落库）

    private var generatingCard: some View {
        VStack(spacing: 14) {
            ProgressView().tint(PP.accentText)
            Text(L10n("Generating first version based on your experience - about 1 minute"))
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
                .multilineTextAlignment(.center)
            Text(L10n("Direction \"{0}\" · You will automatically enter this version of your resume after publishing.", title))
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .multilineTextAlignment(.center)
            // 失败态：错误卡 + 重试（重新 POST 同参）
            if let error {
                PPErrorBanner(error: error) { }
                Button {
                    Task { await generate() }
                } label: {
                    Text(L10n("Retry"))
                        .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                        .frame(minHeight: 44)
                }
                .buttonStyle(.plain)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.top, 60)
    }

    // MARK: 动作

    /// POST /api/directions {title, role_family, jd_text} → 轮询列表直到 latest_history_id 非空（2s × 30）
    private func generate() async {
        let cleanTitle = title.trimmingCharacters(in: .whitespaces)
        guard !cleanTitle.isEmpty else { return }
        busy = true
        error = nil
        defer { busy = false }
        var body: [String: Any] = ["title": cleanTitle, "role_family": roleFamily]
        let jd = jdText.trimmingCharacters(in: .whitespacesAndNewlines)
        if !jd.isEmpty { body["jd_text"] = jd }
        let r: APIResult<DirectionCreateBox> = await app.api.request("POST", "/api/directions", body: body)
        switch r {
        case .ok(let box):
            generatingID = box.direction.id
            // 轮询方向列表（2s × 30 = 60s 上限）——latest_history_id 回填即第一版就绪
            for _ in 0..<30 {
                let rr: APIResult<DirectionsListBox> = await app.api.request("GET", "/api/directions")
                if case .ok(let lb) = rr,
                   let d = lb.directions.first(where: { $0.id == box.direction.id }),
                   let hid = d.latest_history_id, !hid.isEmpty {
                    app.analyticsTrack("direction_first_version_ready", payload: ["direction_id": box.direction.id])
                    goVersion = HistoryIDBox(id: hid)
                    return
                }
                try? await Task.sleep(nanoseconds: 2_000_000_000)
            }
            // 超时兜底：留在等待页给重试（服务端 job 幂等——重试 = 再触发生成）
            error = APIError(code: "GEN_TIMEOUT", message: L10n("This version timed out — tap Retry and give it another minute."))
        case .fail(let e):
            error = e
            if e.code == "DIRECTION_QUOTA" {
                // 免费第 2 个方向（01 §4.3 三选项墙位在客户端呈现）
                showPaywall.wrappedValue = PaywallContext(reason: .directionQuota)
            }
        }
    }
}

// MARK: - historyID 深链载荷（navigationDestination(item:) 需 Identifiable + Hashable——方向/版本两页共用）

struct HistoryIDBox: Identifiable, Hashable {
    let id: String
}
