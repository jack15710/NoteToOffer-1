// StoreKitManager.swift — Apple 内购（StoreKit 2）。
//
// 纪律：
//   - 只把 StoreKit 的 JWS 上报服务端（POST /api/iap/verify），由服务端验签后发权益；
//   - 购买成功必须 finish()（否则每次启动都会重放）；**服务端验签失败时不 finish**，留给重试/启动重放；
//   - 监听 Transaction.updates（续订/退款/家庭共享）并把 JWS 上报，保证权益与 Apple 状态一致；
//   - 恢复购买 = AppStore.sync + currentEntitlements 逐笔上报（服务端按 transaction_id 幂等）；
//   - 商品未配置（无 StoreKit Configuration / App Store Connect 商品）时优雅降级：不崩、不假装有价。
import Foundation
import StoreKit

@MainActor
final class StoreKitManager: ObservableObject {
    static let shared = StoreKitManager()

    /// product_id → SKU（与服务端 applepay.DefaultProducts 一致；服务端可用 APPLE_IAP_PRODUCTS 覆盖）。
    static let productIDs: [String: String] = [
        "com.notetooffer.app.std.monthly": "std_monthly",
        "com.notetooffer.app.std.quarterly": "std_quarterly",
        "com.notetooffer.app.std.annual": "std_annual",
        "com.notetooffer.app.brag.monthly": "brag_monthly",
        "com.notetooffer.app.brag.intro": "brag_intro_first_month",
        "com.notetooffer.app.brag.annual": "brag_annual",
        "com.notetooffer.app.pack.interview": "interview_pack",
        "com.notetooffer.app.pack.review": "review_single",
        "com.notetooffer.app.student.season": "student_season",
        "com.notetooffer.app.student.annual": "student_annual",
        "com.notetooffer.app.student.interviewpack": "student_interview_pack",
    ]

    @Published private(set) var products: [String: Product] = [:]   // productID → Product
    @Published private(set) var loading = false
    @Published private(set) var lastError: String?
    @Published private(set) var purchasing = false

    /// 服务端商品清单/开关（GET /api/iap/products；enabled=false 时任何购买 UI 都不应出现）。
    @Published private(set) var serverProducts: [IAPProductItem] = []
    @Published private(set) var serverEnabled = false
    @Published private(set) var serverConfigured = false
    @Published private(set) var lastVerifiedSKU: String?

    private var updatesTask: Task<Void, Never>?
    private let api = StudentAPI.shared

    private init() {}

    var available: Bool { !products.isEmpty }

    /// 载入商品（无 StoreKit 配置时为空，不报错）。
    func load() async {
        guard !loading else { return }
        loading = true
        defer { loading = false }
        do {
            let list = try await Product.products(for: Array(Self.productIDs.keys))
            var map: [String: Product] = [:]
            for p in list { map[p.id] = p }
            products = map
            lastError = map.isEmpty ? L10n("Product not found (needs to be created in App Store Connect or StoreKit Configuration)") : nil
        } catch {
            lastError = error.localizedDescription
            products = [:]
        }
    }

    /// 拉服务端可售商品与 iap_enabled 开关（只给 DEBUG/后台开关打开后的 UI 用）。
    func loadServerProducts() async {
        switch await api.iapProducts() {
        case .ok(let box):
            serverProducts = box.products
            serverEnabled = box.enabled
            serverConfigured = box.configured
        case .fail(let e):
            lastError = e.message
        }
    }

    /// 客户端监听交易更新（续订/退款/恢复购买）——把 JWS 上报服务端；成功才 finish。
    func startObserving() {
        guard updatesTask == nil else { return }
        updatesTask = Task { [weak self] in
            for await result in Transaction.updates {
                guard let self else { return }
                if case .verified(let txn) = result {
                    let ok = await self.report(jws: result.jwsRepresentation, productID: txn.productID)
                    if ok { await txn.finish() }
                }
            }
        }
    }

    /// 发起购买（按 SKU；学生页沿用）：返回服务端发放结果。
    func purchase(sku: String) async -> Bool {
        guard let productID = Self.productIDs.first(where: { $0.value == sku })?.key else {
            lastError = L10n("Product unavailable (StoreKit or App Store Connect not configured)")
            return false
        }
        return await purchase(productID: productID)
    }

    /// 发起购买（按 product_id；IAP 调试页/以后正式 UI 用）。
    func purchase(productID: String) async -> Bool {
        guard let product = products[productID] else {
            lastError = L10n("Product unavailable (StoreKit or App Store Connect not configured)")
            return false
        }
        purchasing = true
        defer { purchasing = false }
        do {
            let result = try await product.purchase()
            switch result {
            case .success(let verification):
                switch verification {
                case .verified(let txn):
                    let ok = await report(jws: verification.jwsRepresentation, productID: txn.productID)
                    // 失败不 finish：保留交易，下次启动/重试由 Transaction.updates 重放。
                    if ok { await txn.finish() }
                    return ok
                case .unverified:
                    lastError = L10n("App Store could not verify this purchase")
                    return false
                }
            case .userCancelled:
                lastError = L10n("Canceled")
                return false
            case .pending:
                lastError = L10n("Pending approval (e.g. parental consent)")
                return false
            @unknown default:
                lastError = L10n("Unknown purchase result")
                return false
            }
        } catch {
            lastError = error.localizedDescription
            return false
        }
    }

    /// 恢复购买（换机/重装）：逐笔上报，服务端按 transaction_id 幂等。
    func restore() async {
        do {
            try await AppStore.sync()
            for await result in Transaction.currentEntitlements {
                if case .verified(let txn) = result {
                    _ = await report(jws: result.jwsRepresentation, productID: txn.productID)
                }
            }
        } catch {
            lastError = error.localizedDescription
        }
    }

    /// 把 JWS 上报服务端验签并发放权益。返回 true=服务端已确认（含 duplicate）。
    @discardableResult
    func report(jws: String, productID: String) async -> Bool {
        switch await api.verifyIAP(jws: jws, productID: productID) {
        case .ok(let box):
            lastVerifiedSKU = box.sku
            lastError = nil
            return true
        case .fail(let e):
            lastError = L10n("Server-side signature verification failed: {0}", e.message)
            return false
        }
    }

    /// 某 SKU 的本地展示价（无商品返回 nil）。
    func displayPrice(sku: String) -> String? {
        guard let productID = Self.productIDs.first(where: { $0.value == sku })?.key,
              let p = products[productID] else { return nil }
        return p.displayPrice
    }

    /// 某 product_id 的本地展示价（调试页用）。
    func displayPrice(productID: String) -> String? {
        products[productID]?.displayPrice
    }
}
