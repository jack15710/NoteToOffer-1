// V71ProfileMerge.swift — r62：开始评审前合成个人信息（P1-1/P1-2 修复的关键逻辑）。
//
// 背景（reviewer 定位）：
// - PUT /api/resume/profile 是整行 upsert：请求里缺键 = 把该列写成空串；
// - /api/resume/parse 的响应 profile 曾经是「纯解析结果」而不是账号当前 profile，
//   客户端又把它当底整对象覆盖 → 用户手改的邮箱/电话/headline/额外联系方式被解析值回滚。
//
// 因此这里把合成规则抽成纯函数：以服务端返回的账号 profile 为底，解析值只补空，
// 页面输入（用户刚改的）优先。逻辑集中在此，UI 层只负责传参，便于后续复验。
import Foundation

/// 页面「个人信息」卡里用户当前看到/能改的字段。
/// 只有这三项（email/phone/work_authorization）在 startReview 时按「与 profile 不同就以页面为准」
/// 处理——它们是用户刚刚手改过、还没保存的值。
struct V71ProfilePageInputs {
    var name: String = ""
    var email: String = ""
    var phone: String = ""
    var workAuthorization: String = ""
}

/// 合成要 PUT 回账号的 profile。
///
/// 规则（顺序即优先级，低 → 高）：
/// 1. `base`：服务端返回的账号当前 profile（parse 响应已按 fill-only 合并过解析值）。
///    这是底座，绝不能被整对象替换。
/// 2. `parsed`：本次解析出的联系方式。**只补 base 里为空的字段**，不覆盖用户已有值：
///    name/email/phone/location/work_authorization 逐字段填空；links/contacts 整组为空时才补。
///    这样用户手改的邮箱/电话/headline_override/手工加的 links/contacts 都不会被解析值回滚。
/// 3. `pageInputs`：页面输入。name 非空即覆盖（解析会预填 name，用户可能改过）；
///    email/phone/work_authorization 与 base 不同就以页面为准（用户刚改，包括清空）。
///
/// - Parameters:
///   - base: 账号当前 profile（`snapshot.profile` 或 GET /api/resume/profile）。
///   - parsed: 本次 parse 的 contact 字段（可为 nil：走草稿恢复/旧缓存时没有解析结果）。
///   - pageInputs: 页面信息卡当前值。
func mergedProfile(base: V71Profile, parsed: V71ParseContact?,
                   pageInputs: V71ProfilePageInputs) -> V71Profile {
    var merged = base

    // 2) 解析值按字段 fill-only。
    if let parsed = parsed {
        fillIfBlank(&merged.name, firstNonEmpty(parsed.full_name, parsed.name_en))
        fillIfBlank(&merged.email, parsed.email)
        fillIfBlank(&merged.phone, parsed.phone)
        fillIfBlank(&merged.location, parsedLocation(parsed.location))
        fillIfBlank(&merged.work_authorization, parsedWorkAuthorization(parsed.work_authorization))
        if merged.links.isEmpty {
            merged.links = parsedLinks(parsed.links)
        }
        if merged.contacts.isEmpty {
            merged.contacts = parsedContacts(email: parsed.email, phone: parsed.phone)
        }
    }

    // 3) 页面输入优先。name 非空才覆盖（空 name 不代表用户要清空姓名）。
    let pageName = trimmed(pageInputs.name)
    if !pageName.isEmpty { merged.name = pageName }
    applyPageValue(&merged.email, page: pageInputs.email, base: base.email)
    applyPageValue(&merged.phone, page: pageInputs.phone, base: base.phone)
    applyPageValue(&merged.work_authorization, page: pageInputs.workAuthorization,
                   base: base.work_authorization)

    return merged
}

/// profile 是否完全为空。用于 startReview 判断 `snapshot.profile` 是否可用：
/// 草稿恢复出来的 snapshot 只带 id（profile 全空），此时再 GET 一次账号 profile 当底。
/// 不能只看 name——解析预填 name 不代表账号联系方式已经拿到。
func isProfileEmpty(_ p: V71Profile) -> Bool {
    trimmed(p.name).isEmpty && trimmed(p.headline_override).isEmpty
        && p.contacts.isEmpty && p.links.isEmpty
        && trimmed(p.email).isEmpty && trimmed(p.phone).isEmpty
        && trimmed(p.location).isEmpty && trimmed(p.work_authorization).isEmpty
}

// MARK: - 纯函数小工具（fileprivate，避免污染其他文件）

fileprivate func trimmed(_ s: String?) -> String {
    (s ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
}

fileprivate func firstNonEmpty(_ values: String?...) -> String? {
    for v in values {
        let t = trimmed(v)
        if !t.isEmpty { return t }
    }
    return nil
}

/// 只填空：base 已有值就保留（这是「不覆盖用户手改值」的核心）。
fileprivate func fillIfBlank(_ field: inout String, _ value: String?) {
    let v = trimmed(value)
    guard trimmed(field).isEmpty, !v.isEmpty else { return }
    field = v
}

/// 页面值 != profile 值 → 以页面为准（用户刚改）。相同则保留 base（可能已被解析补齐）。
fileprivate func applyPageValue(_ field: inout String, page: String, base: String) {
    let pageValue = trimmed(page)
    if pageValue != trimmed(base) { field = pageValue }
}

/// "city, state, country" 只拼非空段（与服务端 parseContactLocation 一致）。
fileprivate func parsedLocation(_ loc: V71ParseLocation?) -> String? {
    guard let loc = loc else { return nil }
    let parts = [loc.city, loc.state, loc.country]
        .compactMap { trimmed($0) }
        .filter { !$0.isEmpty }
    return parts.isEmpty ? nil : parts.joined(separator: ", ")
}

/// 与服务端 parseContactWorkAuth 一致：status 优先（unknown 视为空），
/// 其次 requires_sponsorship，最后 note。避免把 "unknown" 写进账号资料。
fileprivate func parsedWorkAuthorization(_ wa: V71ParseWorkAuth?) -> String? {
    guard let wa = wa else { return nil }
    let status = trimmed(wa.status)
    if !status.isEmpty, status.lowercased() != "unknown" {
        return status
    }
    if wa.requires_sponsorship == true { return "requires sponsorship" }
    return firstNonEmpty(wa.note)
}

fileprivate func parsedLinks(_ links: [V71ParseLink]?) -> [V71Link] {
    (links ?? []).compactMap { link in
        let url = trimmed(link.url)
        guard !url.isEmpty else { return nil }
        let label = firstNonEmpty(link.label, link.type) ?? ""
        return V71Link(label: label, url: url)
    }
}

fileprivate func parsedContacts(email: String?, phone: String?) -> [V71Contact] {
    var contacts: [V71Contact] = []
    let e = trimmed(email)
    if !e.isEmpty { contacts.append(V71Contact(type: "email", value: e)) }
    let p = trimmed(phone)
    if !p.isEmpty { contacts.append(V71Contact(type: "phone", value: p)) }
    return contacts
}

// MARK: - r63 B2：个人信息保存的 links 合并 / location 拼装（纯函数，便于独立脚本断言）
//
// E2E 回归（2026-11-21）：只改 Email → 保存后
//  1) `https://github.com/Shovon004/micro`（项目仓库）被误删——旧实现用 `contains("github")`
//     把所有含 github 的 URL 都当成账号主页替换；
//  2) `Kolkata, West Bengal, India` → `Kolkata, West Bengal`——旧实现只用 City/State 重拼，
//     把国家等尾部片段丢了。
// 规则：
//  - 只有「主机 + 路径形态」精确匹配账号主页才替换：GitHub = github.com/<user>（恰好 1 段），
//    LinkedIn = linkedin.com/in/<user>（恰好 2 段且第一段为 in）；项目仓库/公司页一律保留。
//  - location 以账号原值为底：用户没改 City/State → 逐字保留；只改一部分时保留其它片段（国家等）。

/// 账号主页链接类型。
enum V71ProfileLinkKind {
    case linkedin
    case github

    var displayLabel: String {
        switch self {
        case .linkedin: return "LinkedIn"
        case .github: return "GitHub"
        }
    }
}

/// 解析出 (host, path segments)。没有协议头的裸域名（github.com/user）补 https:// 再解析；
/// host 去掉前导 www.、path 段小写，便于做形态判断。
private func profileLinkComponents(_ raw: String) -> (host: String, segments: [String])? {
    let text = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !text.isEmpty else { return nil }
    let candidate = text.contains("://") ? text : "https://" + text
    guard let comps = URLComponents(string: candidate), let rawHost = comps.host else { return nil }
    var host = rawHost.lowercased()
    if host.hasPrefix("www.") { host.removeFirst(4) }
    let segments = comps.path.split(separator: "/", omittingEmptySubsequences: true)
        .map { String($0).lowercased() }
    return (host, segments)
}

/// 是否「账号主页」形态（只有这种链接允许被页面字段替换）。
/// github.com/<user> → true；github.com/<user>/<repo> → false。
/// linkedin.com/in/<user>（含 in./www./地区子域）→ true；linkedin.com/company/... → false。
func isProfileAccountHomeLink(_ raw: String, kind: V71ProfileLinkKind) -> Bool {
    guard let (host, segments) = profileLinkComponents(raw) else { return false }
    switch kind {
    case .github:
        return host == "github.com" && segments.count == 1
    case .linkedin:
        let onLinkedIn = host == "linkedin.com" || host.hasSuffix(".linkedin.com")
        return onLinkedIn && segments.count == 2 && segments[0] == "in"
    }
}

/// 从现有 links 里找账号主页 URL（bootstrap 回填页面字段用；项目仓库不会被误选）。
func profileAccountHomeURL(in links: [V71Link], kind: V71ProfileLinkKind) -> String? {
    links.first { isProfileAccountHomeLink($0.url, kind: kind) }?.url
}

/// 合并 links：移除旧「账号主页」，其余链接（项目仓库/作品集/公司页）原样保留，再 append 页面值。
/// 页面值为空 = 清空账号主页（项目链接不会被删）。
func mergeProfileLinks(existing: [V71Link], linkedIn: String, github: String) -> [V71Link] {
    var out = existing
    func apply(_ kind: V71ProfileLinkKind, _ raw: String) {
        let url = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        // 原位替换第一条账号主页（保持 links 顺序、不制造重复）；页面为空则删除账号主页。
        var rebuilt: [V71Link] = []
        var placed = false
        for link in out {
            if isProfileAccountHomeLink(link.url, kind: kind) {
                if !placed && !url.isEmpty {
                    // 值没变就原样保留（含原 label）；变了才换成页面值。
                    let unchanged = link.url.trimmingCharacters(in: .whitespacesAndNewlines) == url
                    rebuilt.append(unchanged ? link : V71Link(label: kind.displayLabel, url: url))
                    placed = true
                }
                continue
            }
            rebuilt.append(link)
        }
        if !placed && !url.isEmpty {
            rebuilt.append(V71Link(label: kind.displayLabel, url: url))
        }
        out = rebuilt
    }
    apply(.linkedin, linkedIn)
    apply(.github, github)
    return out
}

/// 合并 location：账号原值为底，只改用户实际填写的片段，保留 city/state 之外的尾部（国家等）。
/// - City/State 与账号原值一致（用户没改）→ 逐字返回原 location（国家不会丢）。
/// - 只改 City → 保留原 State 与尾部；改 State 同理。
/// - 两栏都空 → 保留原 location（避免 GET 失败时把已有地址清空）。
func mergeProfileLocation(baseLocation: String, city: String, state: String) -> String {
    let newCity = city.trimmingCharacters(in: .whitespacesAndNewlines)
    let newState = state.trimmingCharacters(in: .whitespacesAndNewlines)
    if newCity.isEmpty && newState.isEmpty { return baseLocation }
    let parts = baseLocation.split(separator: ",", omittingEmptySubsequences: false)
        .map { String($0).trimmingCharacters(in: .whitespaces) }
        .filter { !$0.isEmpty }
    let oldCity = parts.first ?? ""
    let oldState = parts.count > 1 ? parts[1] : ""
    let rest = parts.count > 2 ? Array(parts[2...]) : []
    let cityChanged = newCity != oldCity
    let stateChanged = newState != oldState
    if !cityChanged && !stateChanged { return baseLocation }
    let finalCity = cityChanged ? newCity : oldCity
    let finalState = stateChanged ? newState : oldState
    var merged = [finalCity, finalState].filter { !$0.isEmpty }
    merged.append(contentsOf: rest)
    return merged.joined(separator: ", ")
}

/// 合并 contacts：只原位替换 email/phone 两类（保持顺序、不制造重复），
/// location/portfolio 等用户手工项原样保留；页面为空则删除该类型。
func mergeProfileContacts(existing: [V71Contact], email: String, phone: String) -> [V71Contact] {
    var out = existing
    func apply(_ type: String, _ raw: String) {
        let value = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        var rebuilt: [V71Contact] = []
        var placed = false
        for contact in out {
            if contact.type.lowercased() == type {
                if !placed && !value.isEmpty {
                    // 值没变就原样保留；变了才换成页面值。
                    let unchanged = contact.value.trimmingCharacters(in: .whitespacesAndNewlines) == value
                    rebuilt.append(unchanged ? contact : V71Contact(type: type, value: value))
                    placed = true
                }
                continue
            }
            rebuilt.append(contact)
        }
        if !placed && !value.isEmpty {
            rebuilt.append(V71Contact(type: type, value: value))
        }
        out = rebuilt
    }
    apply("email", email)
    apply("phone", phone)
    return out
}
