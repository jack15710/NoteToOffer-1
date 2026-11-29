// PromoAPI.swift — r127 推广中心（邀请码 / 社区发帖领权益）的模型 + 薄 API 封装。
//
// 契约（后端 r127 实现）：
//   GET  /api/promo/me            → invite_code / credits{align,direction,coach} / grants[] / codes_used / pending_claims
//   POST /api/promo/code/redeem   → {code} → granted{align,direction,coach}；409 CODE_ALREADY_USED
//   POST /api/promo/claim/post    → multipart images[]（1–6）+ platform + note
//                                   → status granted|incremental|queued + granted + post_key
// 客户端只展示服务端给的额度，不询问/不计算任何数字。
import Foundation

struct PromoCredits: Codable, Equatable {
    var align: Int?
    var direction: Int?
    var coach: Int?

    var alignCount: Int { align ?? 0 }
    var directionCount: Int { direction ?? 0 }
    var coachCount: Int { coach ?? 0 }
}

struct PromoGrant: Codable {
    var source: String?
    var amount: Int?
    var type: String?
    var created_at: String?

    var sourceLabel: String {
        switch source ?? "" {
        case "invite_download": return L10n("Invite · install")
        case "invite_purchase": return L10n("Invite · purchase")
        case "post": return L10n("Community post")
        default: return source ?? "—"
        }
    }

    var typeLabel: String {
        switch type ?? "" {
        case "align": return L10n("Quick align")
        case "direction": return L10n("Direction mining")
        case "coach": return L10n("Coach")
        default: return type ?? "—"
        }
    }
}

struct PromoMeBox: Codable {
    var invite_code: String?
    var credits: PromoCredits?
    var grants: [PromoGrant]?
    var codes_used: Int?
    var pending_claims: Int?
}

struct PromoRedeemResult: Codable {
    var granted: PromoCredits?
}

struct PromoPostResult: Codable {
    var status: String?
    var granted: PromoCredits?
    var post_key: String?
}

@MainActor
final class PromoAPI {
    static let shared = PromoAPI()
    private let api = APIClient.shared

    func me() async -> APIResult<PromoMeBox> {
        await api.requestTolerant("GET", "/api/promo/me")
    }

    func redeem(code: String) async -> APIResult<PromoRedeemResult> {
        await api.requestTolerant("POST", "/api/promo/code/redeem", body: ["code": code])
    }

    /// 发帖领权益：multipart images[]（1–6 张，已转成 JPEG）+ platform + note。
    func claimPost(images: [Data], platform: String, note: String) async -> APIResult<PromoPostResult> {
        await api.postMultipartImages("/api/promo/claim/post", images: images,
                                      fields: ["platform": platform, "note": note])
    }
}
