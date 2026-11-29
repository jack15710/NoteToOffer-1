// PromoCenterView.swift — r127 推广中心（邀请码 / 社区发帖领权益）。
//
// 数据只来自服务端（GET /api/promo/me）：客户端不计算、不询问任何数字。
// 发帖截图走 multipart images[]（1–6 张 JPEG）+ platform + note；服务端 OCR/去重后返回
// granted|incremental|queued 与本次发放额度。
import SwiftUI
import PhotosUI
import UIKit

struct PromoCenterView: View {
    @EnvironmentObject var app: AppState

    @State private var loading = true
    @State private var me: PromoMeBox?
    @State private var loadError: String?
    @State private var toast: String?

    // 邀请码
    @State private var codeInput = ""
    @State private var redeeming = false
    @State private var redeemError: String?

    // 社区发帖
    @State private var platform = "reddit"
    @State private var pickerItems: [PhotosPickerItem] = []
    @State private var images: [Data] = []
    @State private var loadingImages = false
    @State private var note = ""
    @State private var submitting = false
    @State private var postResult: PromoPostResult?
    @State private var postError: String?

    private let platforms: [(value: String, label: String)] = [
        ("reddit", "Reddit"), ("tiktok", "TikTok"), ("x", "X"),
        ("xiaohongshu", "Xiaohongshu"), ("other", "Other"),
    ]

    private var inviteCode: String { (me?.invite_code ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }

    private var inviteMessage: String {
        L10n("I'm using PivotPath to tailor my resume. Use my invite code {0} to install — first install gets 5 quick align, 5 direction mining and 10 coach credits.", inviteCode)
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                if loading && me == nil {
                    HStack(spacing: 10) {
                        ProgressView().tint(PP.accentText)
                        Text(L10n("Loading…")).font(PP.font(13)).foregroundColor(PP.textMid)
                    }
                    .frame(maxWidth: .infinity).padding(.vertical, 36)
                } else {
                    if let loadError {
                        StudentInlineError(text: loadError)
                        Button(L10n("Retry")) { Task { await load() } }
                            .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                    }
                    inviteCard
                    creditsCard
                    grantsCard
                    redeemCard
                    postCard
                    rulesCard
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Promotion center"))
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .overlay(alignment: .bottom) {
            if let toast {
                Text(toast)
                    .font(PP.font(12)).foregroundColor(PP.toastText)
                    .padding(.horizontal, 14).padding(.vertical, 8)
                    .background(Capsule().fill(PP.toastBg))
                    .padding(.bottom, 30)
                    .transition(.opacity)
            }
        }
        .ppDismissKeyboardOnTap()
    }

    // MARK: - 邀请码 / 分享

    private var inviteCard: some View {
        promoCard(title: L10n("My invite code"), icon: "gift.fill") {
            HStack(spacing: 10) {
                Text(inviteCode.isEmpty ? "—" : inviteCode)
                    .font(.system(size: 24, weight: .bold, design: .monospaced))
                    .foregroundColor(PP.accentText)
                    .textSelection(.enabled)
                Spacer(minLength: 0)
                Button {
                    UIPasteboard.general.string = inviteCode
                    showToast(L10n("Copied"))
                } label: {
                    Label(L10n("Copy"), systemImage: "doc.on.doc")
                        .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                        .padding(.horizontal, 10).frame(height: 34)
                        .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 9)))
                }
                .buttonStyle(.plain)
                .disabled(inviteCode.isEmpty)
                if !inviteCode.isEmpty {
                    ShareLink(item: inviteMessage) {
                        Label(L10n("Share invite"), systemImage: "square.and.arrow.up")
                            .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                            .padding(.horizontal, 10).frame(height: 34)
                            .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 9)))
                    }
                }
            }
            Text(L10n("First install with your code: 5 quick align, 5 direction mining and 10 coach credits."))
                .font(PP.font(11)).foregroundColor(PP.textLow)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    // MARK: - 权益概览

    private var creditsCard: some View {
        promoCard(title: L10n("Credits"), icon: "sparkles") {
            HStack(spacing: 10) {
                creditTile(L10n("Quick align"), me?.credits?.alignCount, tint: PP.accentText)
                creditTile(L10n("Direction mining"), me?.credits?.directionCount, tint: PP.blue)
                creditTile(L10n("Coach"), me?.credits?.coachCount, tint: PP.violet)
            }
        }
    }

    private func creditTile(_ label: String, _ value: Int?, tint: Color) -> some View {
        VStack(spacing: 3) {
            Text("\(value ?? 0)")
                .font(.system(size: 22, weight: .bold, design: .rounded)).foregroundColor(tint)
            Text(label).font(PP.font(10)).foregroundColor(PP.textLow).lineLimit(1)
        }
        .frame(maxWidth: .infinity).padding(.vertical, 10)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous)))
    }

    // MARK: - 累计获得

    private var grantsCard: some View {
        promoCard(title: L10n("Earned so far"), icon: "clock.arrow.circlepath") {
            let grants = me?.grants ?? []
            if grants.isEmpty {
                Text(L10n("No rewards yet.")).font(PP.font(12)).foregroundColor(PP.textLow)
            } else {
                VStack(spacing: 0) {
                    ForEach(Array(grants.enumerated()), id: \.offset) { idx, g in
                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                            Text(g.sourceLabel).font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
                            Text("+\(g.amount ?? 0) \(g.typeLabel)")
                                .font(PP.font(11)).foregroundColor(PP.green)
                            Spacer(minLength: 6)
                            if let date = g.created_at, !date.isEmpty {
                                Text(String(date.prefix(10))).font(PP.font(10)).foregroundColor(PP.textLow)
                            }
                        }
                        .padding(.vertical, 7)
                        if idx != grants.count - 1 { Divider().background(PP.hairline) }
                    }
                }
            }
        }
    }

    // MARK: - 填写邀请码

    private var redeemCard: some View {
        promoCard(title: L10n("Redeem an invite code"), icon: "ticket.fill") {
            if (me?.codes_used ?? 0) > 0 {
                Text(L10n("Each account can use one invite code, once."))
                    .font(PP.font(12)).foregroundColor(PP.textMid)
            } else {
                HStack(spacing: 8) {
                    TextField(L10n("Enter invite code"), text: $codeInput)
                        .textInputAutocapitalization(.characters)
                        .autocorrectionDisabled()
                        .font(PP.font(15))
                        .padding(10)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                    Button {
                        Task { await redeem() }
                    } label: {
                        HStack(spacing: 6) {
                            if redeeming { ProgressView().controlSize(.mini) }
                            Text(redeeming ? L10n("Redeeming…") : L10n("Redeem"))
                        }
                        .font(PP.font(13, .semibold)).foregroundColor(PP.onColor)
                        .padding(.horizontal, 14).frame(height: 42)
                        .background((codeInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || redeeming ? PP.bgCardHi : PP.accent)
                            .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                    }
                    .buttonStyle(.plain)
                    .disabled(codeInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || redeeming)
                }
                if let redeemError {
                    Text(redeemError).font(PP.font(12)).foregroundColor(PP.red)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }

    // MARK: - 社区发帖

    private var postCard: some View {
        promoCard(title: L10n("Community post reward"), icon: "photo.on.rectangle.angled") {
            VStack(alignment: .leading, spacing: 10) {
                Picker(L10n("Platform"), selection: $platform) {
                    ForEach(platforms, id: \.value) { p in
                        Text(L10n(p.label)).tag(p.value)
                    }
                }
                .pickerStyle(.segmented)

                PhotosPicker(selection: $pickerItems, maxSelectionCount: 6, matching: .images) {
                    Label(L10n("Post screenshots (1–6)"), systemImage: "photo.badge.plus")
                        .font(PP.font(13, .semibold)).foregroundColor(PP.accentText)
                        .frame(maxWidth: .infinity, minHeight: 42)
                        .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                }
                .onChange(of: pickerItems) { _, items in
                    Task { await loadImages(items) }
                }

                if loadingImages {
                    HStack(spacing: 6) {
                        ProgressView().controlSize(.mini)
                        Text(L10n("Preparing images…")).font(PP.font(11)).foregroundColor(PP.textLow)
                    }
                } else if !images.isEmpty {
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 8) {
                            ForEach(Array(images.enumerated()), id: \.offset) { idx, data in
                                if let img = UIImage(data: data) {
                                    Image(uiImage: img)
                                        .resizable().scaledToFill()
                                        .frame(width: 64, height: 64)
                                        .clipShape(RoundedRectangle(cornerRadius: 9, style: .continuous))
                                        .overlay(alignment: .topTrailing) {
                                            Button {
                                                images.remove(at: idx)
                                                pickerItems = []
                                            } label: {
                                                Image(systemName: "xmark.circle.fill")
                                                    .font(.system(size: 13))
                                                    .foregroundColor(PP.textHi)
                                                    .background(Circle().fill(PP.bgCard))
                                            }
                                            .buttonStyle(.plain)
                                            .padding(2)
                                        }
                                }
                            }
                        }
                    }
                }

                TextField(L10n("Note (optional)"), text: $note, axis: .vertical)
                    .lineLimit(2...4)
                    .font(PP.font(13))
                    .padding(10)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))

                Button {
                    Task { await submitPost() }
                } label: {
                    HStack(spacing: 6) {
                        if submitting { ProgressView().controlSize(.mini) }
                        Text(submitting ? L10n("Submitting…") : L10n("Submit post"))
                            .font(PP.font(14, .semibold)).foregroundColor(PP.onColor)
                    }
                    .frame(maxWidth: .infinity).frame(height: 46)
                    .background((images.isEmpty || images.count > 6 || submitting ? PP.bgCardHi : PP.accent)
                        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous)))
                }
                .buttonStyle(.plain)
                .disabled(images.isEmpty || images.count > 6 || submitting)

                if let postError {
                    Text(postError).font(PP.font(12)).foregroundColor(PP.red)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let result = postResult {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(postStatusText(result.status))
                            .font(PP.font(13, .semibold)).foregroundColor(PP.green)
                        if let g = result.granted {
                            Text(grantedText(g)).font(PP.font(12)).foregroundColor(PP.textMid)
                        }
                    }
                    .padding(10)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(PP.green.opacity(0.10).clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                }
            }
        }
    }

    private var rulesCard: some View {
        DisclosureGroup {
            VStack(alignment: .leading, spacing: 7) {
                ruleLine(L10n("Post ≥100 characters: +5 quick align / +5 direction / +10 coach"))
                ruleLine(L10n("Each new comment: +1 / +1 / +2"))
                ruleLine(L10n("The same post/comment is never rewarded twice"))
                ruleLine(L10n("Credits are non-transferable and never expire"))
            }
            .padding(.top, 8)
        } label: {
            Text(L10n("Rules")).font(PP.font(14, .bold)).foregroundColor(PP.textHi)
        }
        .tint(PP.textLow)
        .padding(14)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).strokeBorder(PP.hairline, lineWidth: 1))
    }

    private func ruleLine(_ text: String) -> some View {
        HStack(alignment: .top, spacing: 7) {
            Text("·").font(PP.font(13, .bold)).foregroundColor(PP.textLow)
            Text(text).font(PP.font(12)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func promoCard<Content: View>(title: String, icon: String,
                                           @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Label(title, systemImage: icon)
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            content()
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).strokeBorder(PP.hairline, lineWidth: 1))
    }

    // MARK: - 动作

    private func load() async {
        loading = true
        loadError = nil
        switch await PromoAPI.shared.me() {
        case .ok(let box):
            me = box
        case .fail(let e):
            loadError = e.message
        }
        loading = false
    }

    private func redeem() async {
        let code = codeInput.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !code.isEmpty, !redeeming else { return }
        redeeming = true
        redeemError = nil
        defer { redeeming = false }
        switch await PromoAPI.shared.redeem(code: code) {
        case .ok:
            codeInput = ""
            showToast(L10n("Invite code accepted — credits added."))
            await load()
        case .fail(let e):
            redeemError = e.code == "CODE_ALREADY_USED"
                ? L10n("This invite code has already been used.")
                : e.message
        }
    }

    @MainActor
    private func loadImages(_ items: [PhotosPickerItem]) async {
        // 清空 picker（例如移除某张截图）时保留已处理好的 images；重新选择会整体替换。
        guard !items.isEmpty else { return }
        loadingImages = true
        defer { loadingImages = false }
        var out: [Data] = []
        for item in items.prefix(6) {
            if let data = try? await item.loadTransferable(type: Data.self),
               let jpeg = Self.jpegData(from: data) {
                out.append(jpeg)
            }
        }
        images = out
    }

    private func submitPost() async {
        guard (1...6).contains(images.count), !submitting else {
            postError = L10n("Please choose 1–6 screenshots.")
            return
        }
        submitting = true
        postError = nil
        postResult = nil
        defer { submitting = false }
        switch await PromoAPI.shared.claimPost(images: images, platform: platform, note: note) {
        case .ok(let result):
            postResult = result
            pickerItems = []
            images = []
            note = ""
            await load()
        case .fail(let e):
            postError = e.message
        }
    }

    private func postStatusText(_ status: String?) -> String {
        switch status ?? "" {
        case "granted": return L10n("Granted")
        case "incremental": return L10n("Incremental reward granted")
        case "queued": return L10n("Submitted — under review")
        default: return L10n("Submitted")
        }
    }

    private func grantedText(_ g: PromoCredits) -> String {
        L10n("+{0} quick align · +{1} direction · +{2} coach", g.alignCount, g.directionCount, g.coachCount)
    }

    private func showToast(_ text: String) {
        withAnimation(.easeInOut(duration: 0.15)) { toast = text }
        Task { @MainActor in
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            withAnimation(.easeInOut(duration: 0.2)) { toast = nil }
        }
    }

    /// 统一转成 JPEG（≤1600px，质量 0.75）供服务端 OCR；避免 HEIC 等格式无法识别/过大。
    private static func jpegData(from data: Data) -> Data? {
        guard let image = UIImage(data: data) else { return nil }
        let maxSide: CGFloat = 1600
        let longest = max(image.size.width, image.size.height)
        let scale = longest > maxSide ? maxSide / longest : 1
        let target = CGSize(width: max(1, image.size.width * scale),
                            height: max(1, image.size.height * scale))
        let renderer = UIGraphicsImageRenderer(size: target)
        let resized = renderer.image { _ in image.draw(in: CGRect(origin: .zero, size: target)) }
        return resized.jpegData(compressionQuality: 0.75)
    }
}
