// IAPModels.swift — r71 IAP（StoreKit 2）服务端契约模型。
//
// 口径：App 当前不展示购买入口；这些模型只服务「我的 → 账号/权益」里的 DEBUG 隐藏开关
// 与以后 iap_enabled 打开后的正式 UI。
import Foundation

/// POST /api/iap/verify 回执（只取客户端需要的字段）。
struct IAPVerifyBox: Decodable {
    var duplicate: Bool
    var sku: String
    var productID: String

    enum CodingKeys: String, CodingKey { case duplicate, sku, productID = "product_id" }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        duplicate = (try? c.decodeIfPresent(Bool.self, forKey: .duplicate)) ?? false
        sku = (try? c.decodeIfPresent(String.self, forKey: .sku)) ?? ""
        productID = (try? c.decodeIfPresent(String.self, forKey: .productID)) ?? ""
    }
}

/// GET /api/iap/products 单项。
struct IAPProductItem: Decodable, Identifiable {
    var productID: String
    var sku: String
    var name: String
    var kind: String
    var price: Double
    var currency: String
    var catalogMissing: Bool

    var id: String { sku }

    enum CodingKeys: String, CodingKey {
        case productID = "product_id", sku, name, kind, price, currency, catalogMissing = "catalog_missing"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        productID = (try? c.decodeIfPresent(String.self, forKey: .productID)) ?? ""
        sku = (try? c.decodeIfPresent(String.self, forKey: .sku)) ?? ""
        name = (try? c.decodeIfPresent(String.self, forKey: .name)) ?? ""
        kind = (try? c.decodeIfPresent(String.self, forKey: .kind)) ?? ""
        price = (try? c.decodeIfPresent(Double.self, forKey: .price)) ?? 0
        currency = (try? c.decodeIfPresent(String.self, forKey: .currency)) ?? "USD"
        catalogMissing = (try? c.decodeIfPresent(Bool.self, forKey: .catalogMissing)) ?? false
    }
}

/// GET /api/iap/products 回执（enabled = 后台 iap_enabled 开关）。
struct IAPProductsBox: Decodable {
    var enabled: Bool
    var configured: Bool
    var bundleID: String
    var products: [IAPProductItem]

    enum CodingKeys: String, CodingKey { case enabled, configured, bundleID = "bundle_id", products }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        enabled = (try? c.decodeIfPresent(Bool.self, forKey: .enabled)) ?? false
        configured = (try? c.decodeIfPresent(Bool.self, forKey: .configured)) ?? false
        bundleID = (try? c.decodeIfPresent(String.self, forKey: .bundleID)) ?? ""
        products = (try? c.decodeIfPresent([IAPProductItem].self, forKey: .products)) ?? []
    }
}
