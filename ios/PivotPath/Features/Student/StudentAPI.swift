// StudentAPI.swift — 学生模式薄封装（每个端点一个 async 方法，统一返回 APIResult<T>）。
//
// 纪律：
//   - APIClient / AppState 都是 @MainActor，本类同样 @MainActor（网络仍悬挂在 URLSession，不阻塞 UI）。
//   - 统一状态：mode / profile / loading / lastError（页面只读这些做顶部提示，不各自解析错误）。
//   - 导出端点（/record/export）返回裸文件而不是信封 —— 走独立 raw 下载，不用 request<T>。
import Foundation
import Combine

@MainActor
final class StudentAPI: ObservableObject {
    static let shared = StudentAPI()

    private let api = APIClient.shared

    /// 当前模式（student / professional / nil=未选）
    @Published var mode: String?
    /// 学生档案（未 onboarding = nil）
    @Published var profile: StudentProfile?
    /// 全局请求中（页面可显示细进度条；不阻塞交互）
    @Published var loading = false
    /// 最近一次失败（页面顶部行内提示；成功一次即清）
    @Published var lastError: APIError?

    private init() {}

    // MARK: - 统一出口

    @discardableResult
    private func finish<T>(_ r: APIResult<T>) -> APIResult<T> {
        switch r {
        case .ok:
            lastError = nil
        case .fail(let e):
            lastError = e
        }
        return r
    }

    // MARK: - 0. 入口与模式

    func entry() async -> APIResult<StudentEntryBox> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentEntryBox> = await api.request("GET", "/api/student/entry")
        if case .ok(let box) = r {
            if !box.mode.isEmpty { mode = box.mode }
        }
        return finish(r)
    }

    func setMode(_ newMode: String) async -> APIResult<StudentModeBox> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentModeBox> = await api.request("POST", "/api/student/mode", body: ["mode": newMode])
        if case .ok(let box) = r {
            mode = box.mode.isEmpty ? newMode : box.mode
            profile = box.profile
        }
        return finish(r)
    }

    // MARK: - 1. Onboarding / Profile

    func options() async -> APIResult<StudentOptionsBox> {
        let r: APIResult<StudentOptionsBox> = await api.request("GET", "/api/student/options", auth: false)
        return finish(r)
    }

    func onboarding(schoolID: String, major: String, degree: String, gradTerm: String,
                    gradYear: Int, isInternational: Bool, targetDirection: String,
                    consentAggregate: Bool) async -> APIResult<StudentOnboardingBox> {
        loading = true
        defer { loading = false }
        let body: [String: Any] = [
            "school_id": schoolID,
            "major": major,
            "degree": degree,
            "grad_term": gradTerm,
            "grad_year": gradYear,
            "is_international": isInternational,
            "target_direction": targetDirection,
            "consent_aggregate": consentAggregate,
        ]
        let r: APIResult<StudentOnboardingBox> = await api.request("POST", "/api/student/onboarding", body: body)
        if case .ok(let box) = r {
            profile = box.profile
            if !box.accountMode.isEmpty { mode = box.accountMode }
        }
        return finish(r)
    }

    /// GET /api/student/profile（同时刷新本类 mode/profile 与 lastError=非 PROFILE_MISSING 时）
    func loadProfile() async -> APIResult<StudentProfileBox> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentProfileBox> = await api.request("GET", "/api/student/profile")
        if case .ok(let box) = r {
            profile = box.profile
            if !box.mode.isEmpty { mode = box.mode }
        }
        return finish(r)
    }

    func updateProfile(patch: [String: Any]) async -> APIResult<StudentProfileBox> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentProfileBox> = await api.request("PUT", "/api/student/profile", body: patch)
        if case .ok(let box) = r {
            profile = box.profile
            if !box.mode.isEmpty { mode = box.mode }
        }
        return finish(r)
    }

    // MARK: - 2. Home / Timeline

    func home() async -> APIResult<StudentHome> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentHome> = await api.request("GET", "/api/student/home")
        return finish(r)
    }

    func timeline() async -> APIResult<StudentTimelineBox> {
        let r: APIResult<StudentTimelineBox> = await api.request("GET", "/api/student/timeline")
        return finish(r)
    }

    // MARK: - 3. 方向

    func directions() async -> APIResult<StudentDirectionsBox> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentDirectionsBox> = await api.request("GET", "/api/student/directions")
        return finish(r)
    }

    func resolveDirection(_ direction: String) async -> APIResult<StudentResolveBox> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentResolveBox> = await api.request("POST", "/api/student/directions/resolve",
                                                               body: ["direction": direction])
        if case .ok(let box) = r, var p = profile {
            p.targetDirection = box.direction.isEmpty ? p.targetDirection : box.direction
            profile = p
        }
        return finish(r)
    }

    // MARK: - 4. 路径 / 计划

    func path(direction: String) async -> APIResult<StudentPathBox> {
        loading = true
        defer { loading = false }
        var path = "/api/student/paths"
        if !direction.isEmpty {
            let enc = direction.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? direction
            path += "?direction=\(enc)"
        }
        let r: APIResult<StudentPathBox> = await api.request("GET", path)
        return finish(r)
    }

    func plans() async -> APIResult<StudentPlansBox> {
        let r: APIResult<StudentPlansBox> = await api.request("GET", "/api/student/paths/plan")
        return finish(r)
    }

    func addPlan(direction: String, title: String, evidence: String, deadline: String,
                 sourceKind: String, sourceRef: String) async -> APIResult<StudentPlanAddBox> {
        let body: [String: Any] = [
            "direction": direction, "title": title, "evidence": evidence,
            "deadline": deadline, "source_kind": sourceKind, "source_ref": sourceRef,
        ]
        let r: APIResult<StudentPlanAddBox> = await api.request("POST", "/api/student/paths/plan", body: body)
        return finish(r)
    }

    // MARK: - 5. Brag / 活动教练

    func brags() async -> APIResult<StudentBragsBox> {
        let r: APIResult<StudentBragsBox> = await api.request("GET", "/api/student/brags")
        return finish(r)
    }

    func createBrag(text: String, tags: [String], occurredAt: String,
                    visibility: String, evidence: StudentBragEvidence) async -> APIResult<StudentBrag> {
        let body: [String: Any] = [
            "text": text,
            "tags": tags,
            "occurred_at": occurredAt,
            "visibility": visibility,
            "evidence": evidence.asBody,
        ]
        let r: APIResult<StudentBrag> = await api.request("POST", "/api/student/brags", body: body)
        return finish(r)
    }

    func activityAdvice(activity: String, type: String, hours: Int,
                        direction: String) async -> APIResult<StudentAdvice> {
        let body: [String: Any] = [
            "activity": activity, "type": type, "hours": hours, "direction": direction,
        ]
        loading = true
        defer { loading = false }
        let r: APIResult<StudentAdvice> = await api.request("POST", "/api/student/activity-advice", body: body)
        return finish(r)
    }

    // MARK: - 6. 学生简历

    func resume() async -> APIResult<StudentResumeBox> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentResumeBox> = await api.request("GET", "/api/student/resume")
        return finish(r)
    }

    func saveEducation(_ ed: StudentEducation) async -> APIResult<StudentResume> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentResume> = await api.request("PUT", "/api/student/resume/education", body: ed.asBody)
        return finish(r)
    }

    func saveActivities(_ activities: [StudentResumeActivity]) async -> APIResult<StudentResume> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentResume> = await api.request("PUT", "/api/student/resume/activities",
                                                            body: ["activities": activities.map { $0.asBody }])
        return finish(r)
    }

    func courseSuggestion() async -> APIResult<StudentCourseSuggestionBox> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentCourseSuggestionBox> = await api.request("GET", "/api/student/resume/courses/suggestion")
        return finish(r)
    }

    func applyCourses(_ courses: [String]) async -> APIResult<StudentResume> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentResume> = await api.request("PUT", "/api/student/resume/courses",
                                                            body: ["courses": courses, "confirm": true])
        return finish(r)
    }

    func exportResume(format: String) async -> APIResult<StudentExportBox> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentExportBox> = await api.request("POST", "/api/student/resume/export",
                                                               body: ["format": format])
        return finish(r)
    }

    // MARK: - 7. Career Record / 分享 / 权益

    func record() async -> APIResult<StudentRecordBox> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentRecordBox> = await api.request("GET", "/api/student/record")
        return finish(r)
    }

    /// 记录导出（裸文件下载，不走信封）。format: json | md
    func downloadRecord(format: String) async -> APIResult<StudentDownload> {
        loading = true
        defer { loading = false }
        guard let url = Self.rawURL(base: api.baseURL, path: "/api/student/record/export",
                                    query: ["format": format]) else {
            let e = APIError(code: "BAD_URL", message: "导出地址不合法")
            lastError = e
            return .fail(e)
        }
        var req = URLRequest(url: url)
        req.httpMethod = "GET"
        req.timeoutInterval = 45
        if let token = api.accessToken {
            req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        req.setValue(api.deviceID, forHTTPHeaderField: "X-Device-ID")
        do {
            let (data, resp) = try await URLSession.shared.data(for: req)
            guard let http = resp as? HTTPURLResponse else {
                let e = APIError(code: "NETWORK", message: "无响应")
                lastError = e
                return .fail(e)
            }
            if http.statusCode == 200 {
                let fallback = "career-record.\(format == "md" ? "md" : "json")"
                let out = StudentDownload(data: data,
                                          filename: Self.filename(from: http, fallback: fallback))
                lastError = nil
                return .ok(out)
            }
            let env = try? JSONDecoder().decode(Envelope<EmptyPayload>.self, from: data)
            let e = APIError(code: env?.errorCode ?? "HTTP_\(http.statusCode)",
                             message: env?.message ?? "导出失败（\(http.statusCode)）")
            lastError = e
            return .fail(e)
        } catch {
            let e = APIError(code: "NETWORK", message: "连不上服务器，导出失败")
            lastError = e
            return .fail(e)
        }
    }

    func deleteData(reason: String) async -> APIResult<StudentDeleteBox> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentDeleteBox> = await api.request("DELETE", "/api/student/data",
                                                              body: ["confirm": true, "reason": reason])
        if case .ok = r {
            profile = nil
        }
        return finish(r)
    }

    func shareCard(kind: String = "direction") async -> APIResult<StudentShareCard> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentShareCard> = await api.request("POST", "/api/student/share-card",
                                                               body: ["kind": kind])
        return finish(r)
    }

    func referral() async -> APIResult<StudentReferralBox> {
        let r: APIResult<StudentReferralBox> = await api.request("GET", "/api/student/referral")
        return finish(r)
    }

    func entitlements() async -> APIResult<StudentEntitlementsBox> {
        let r: APIResult<StudentEntitlementsBox> = await api.request("GET", "/api/student/entitlements")
        return finish(r)
    }

    // MARK: - 9. 投递板（apply checklist）

    func applications() async -> APIResult<StudentApplicationBox> {
        loading = true
        defer { loading = false }
        let r: APIResult<StudentApplicationBox> = await api.request("GET", "/api/student/applications")
        return finish(r)
    }

    func applyChecklist() async -> APIResult<StudentApplyChecklist> {
        let r: APIResult<StudentApplyChecklist> = await api.request("GET", "/api/student/apply/checklist")
        return finish(r)
    }

    func createApplication(_ body: [String: Any]) async -> APIResult<StudentApplication> {
        let r: APIResult<StudentApplication> = await api.request("POST", "/api/student/applications", body: body)
        return finish(r)
    }

    func updateApplication(id: String, _ body: [String: Any]) async -> APIResult<StudentApplication> {
        let r: APIResult<StudentApplication> = await api.request("PATCH", "/api/student/applications/\(id)", body: body)
        return finish(r)
    }

    func deleteApplication(id: String) async -> APIResult<StudentSimpleOK> {
        let r: APIResult<StudentSimpleOK> = await api.request("DELETE", "/api/student/applications/\(id)")
        return finish(r)
    }

    // MARK: - 10. 支付（报价/下单）

    func paymentQuote(sku: String, coupon: String = "") async -> APIResult<StudentQuoteBox> {
        var path = "/api/student/payments/quote?sku=\(sku)"
        if !coupon.isEmpty {
            let enc = coupon.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? coupon
            path += "&coupon=\(enc)"
        }
        let r: APIResult<StudentQuoteBox> = await api.request("GET", path)
        return finish(r)
    }

    func createPaymentOrder(sku: String, coupon: String, idempotencyKey: String,
                            provider: String = "mock") async -> APIResult<StudentOrderBox> {
        var body: [String: Any] = ["sku": sku, "idempotency_key": idempotencyKey, "provider": provider]
        if !coupon.isEmpty { body["coupon_code"] = coupon }
        let r: APIResult<StudentOrderBox> = await api.request("POST", "/api/student/payments/orders", body: body)
        return finish(r)
    }

    // MARK: - 10.5 社团/校园 code（学生直达 + Pro 天数）

    func redeemOrgCode(_ code: String) async -> APIResult<StudentOrgCodeBox> {
        let r: APIResult<StudentOrgCodeBox> = await api.request("POST", "/api/student/org-code",
                                                               body: ["code": code])
        return finish(r)
    }

    // MARK: - 10.6 学生身份验证

    func verification() async -> APIResult<StudentVerificationStatus> {
        let r: APIResult<StudentVerificationStatus> = await api.request("GET", "/api/student/verification")
        return finish(r)
    }

    func startVerification(email: String) async -> APIResult<StudentVerificationStart> {
        let r: APIResult<StudentVerificationStart> = await api.request("POST", "/api/student/verification/start",
                                                                       body: ["email": email])
        return finish(r)
    }

    func confirmVerification(email: String, code: String) async -> APIResult<StudentVerificationStatus> {
        let r: APIResult<StudentVerificationStatus> = await api.request("POST", "/api/student/verification/confirm",
                                                                        body: ["email": email, "code": code])
        return finish(r)
    }

    // MARK: - 11. Apple 内购（StoreKit 2 JWS 上报）

    func verifyAppleTransaction(signedTransaction: String) async -> APIResult<StudentAppleVerifyBox> {
        let r: APIResult<StudentAppleVerifyBox> = await api.request(
            "POST", "/api/student/payments/apple/verify",
            body: ["signed_transaction": signedTransaction])
        return finish(r)
    }

    /// r71 IAP（StoreKit 2）：统一入口；服务端验签后发权益（同一 transaction 幂等）。
    func verifyIAP(jws: String, productID: String) async -> APIResult<IAPVerifyBox> {
        let r: APIResult<IAPVerifyBox> = await api.request(
            "POST", "/api/iap/verify",
            body: ["jws": jws, "product_id": productID])
        return finish(r)
    }

    /// r71：当前可售商品与映射（含后台 iap_enabled 开关；当前 App 不展示购买入口）。
    func iapProducts() async -> APIResult<IAPProductsBox> {
        let r: APIResult<IAPProductsBox> = await api.request("GET", "/api/iap/products")
        return finish(r)
    }

    func appleProducts() async -> APIResult<StudentAppleProductsBox> {
        let r: APIResult<StudentAppleProductsBox> = await api.request("GET", "/api/student/payments/apple/products")
        return finish(r)
    }

    func myPaymentOrders() async -> APIResult<StudentOrderListBox> {
        let r: APIResult<StudentOrderListBox> = await api.request("GET", "/api/student/payments/orders")
        return finish(r)
    }

    // MARK: - 工具

    private static func rawURL(base: URL, path: String, query: [String: String]) -> URL? {
        guard var comps = URLComponents(url: base, resolvingAgainstBaseURL: false) else { return nil }
        let basePath = base.path.hasSuffix("/") ? String(base.path.dropLast()) : base.path
        let rawPath = path.hasPrefix("/") ? path : "/" + path
        comps.path = basePath + rawPath
        comps.queryItems = query.map { URLQueryItem(name: $0.key, value: $0.value) }
        return comps.url
    }

    private static func filename(from http: HTTPURLResponse, fallback: String) -> String {
        guard let disposition = http.value(forHTTPHeaderField: "Content-Disposition") else { return fallback }
        // attachment; filename="career-record.json"
        for part in disposition.split(separator: ";") {
            let seg = part.trimmingCharacters(in: .whitespaces)
            guard seg.lowercased().hasPrefix("filename=") else { continue }
            var name = String(seg.dropFirst("filename=".count))
            name = name.trimmingCharacters(in: CharacterSet(charactersIn: "\""))
            if !name.isEmpty { return name }
        }
        return fallback
    }
}

/// 错误信封解码占位（导出失败时服务端回 {"ok":false,...}）
struct EmptyPayload: Decodable {}
