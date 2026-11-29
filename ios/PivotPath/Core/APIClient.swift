// APIClient.swift — PivotPath 统一 API 客户端。
//
// 纪律（继承 alpha14 契约）：
//   - 信封：成功 {"ok":true,"data":...}；失败 {"ok":false,"error_code":"...","message":"..."}
//   - 401 自动用 refresh token 轮换一次（旋转生效：旧 refresh 复用被拒）
//   - /api/config/public 走 ETag 缓存（304 命中省流量）
//   - 所有错误 surfaced 为 APIError（error_code 驱动 UI 分支：QUOTA_EXCEEDED→付费墙）
import Foundation
import Security
#if canImport(UIKit)
import UIKit
#endif

private struct PPErrorBox: Decodable {
    let error_code: String?
    let message: String?
}

// MARK: - 错误

struct APIError: Error, Identifiable {
    let code: String
    let message: String
    var id: String { code }
    var isQuota: Bool { code == "QUOTA_EXCEEDED" }
    var isEntitlement: Bool { code == "ENTITLEMENT_MISSING" }
    var isAuth: Bool { code == "UNAUTHORIZED" }
}

enum APIResult<T> {
    case ok(T)
    case fail(APIError)
}

/// v7.1 r12：带鉴权下载的裸文件（简历导出 PDF/DOCX）。
struct DownloadedFile {
    let data: Data
    let filename: String
    let contentType: String
    /// r45e：服务端 `X-PP-Missing-Fields`（逗号分隔，如 `linkedin,phone`）。
    /// 只有 r45b 之后的导出接口会下发；旧接口没有该头时为空数组，现有导出行为不变。
    var missingFields: [String] = []
}

// MARK: - 信封

struct Envelope<T: Decodable>: Decodable {
    let ok: Bool
    let data: T?
    let errorCode: String?
    let message: String?
    enum CodingKeys: String, CodingKey {
        case ok, data
        case errorCode = "error_code"
        case message
    }
}

// MARK: - 客户端

// @MainActor（与 AppState 同款）：async 方法默认跑在全局并发执行器上，旧实现直接在后台线程
// 写 @Published 的 accessToken/baseURL——objectWillChange 跨线程发布 + 非线程安全类型并发读写。
// 隔离到主线程后网络仍在 URLSession 悬挂点异步执行，不阻塞 UI。
@MainActor
final class APIClient: ObservableObject {
    static let shared = APIClient()

    @Published var baseURL: URL {
        didSet {
            #if DEBUG
            UserDefaults.standard.set(baseURL.absoluteString, forKey: "pp.base_url")
            #endif
        }
    }
    /// 仅 Release 关注：Info.plist 的 PPAPIBaseURL 为空/非法时置位。
    /// 启动门据此显示明确配置错误，绝不静默连局域网 192.168 测试地址。
    @Published private(set) var configurationError: String?
    @Published var accessToken: String?
    /// Debug-only local default：模拟器回环；真机用 Mac 的 mDNS 名。
    /// 不再写死 192.168.1.42（旧地址会把真机静默带到错误网段）。
    static var localDefaultBaseURL: URL {
        #if targetEnvironment(simulator)
        return URL(string: "http://127.0.0.1:18080")!
        #else
        return URL(string: "http://hejiedeMacBook-Air.local:18080")!
        #endif
    }

    private static let legacyLANHost = "192.168.1.42"
    private var refreshToken: String?
    // 在途 refresh（并发 401 时后来者 await 同一结果——替代旧 refreshing 布尔的直接判失败）
    private var refreshTask: Task<Bool, Never>?

    private lazy var decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.dateDecodingStrategy = .iso8601
        return d
    }()

    /// r24：请求通道。首页把请求分到三条独立连接池，避免互相拖累：
    /// · standard：其它所有页面（沿用 URLSession.shared，行为不变）；
    /// · core：首页核心区 status/history/profile + 岗位预览（连接数 6，启动期后台请求占不满）；
    /// · optional：首页可选区 invite/paywall/plan/interview/review（连接数 12，挂住也不占核心池）。
    enum RequestLane {
        case standard
        case core
        case optional
    }

    private static let coreSession: URLSession = {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.timeoutIntervalForRequest = 15
        cfg.timeoutIntervalForResource = 30
        cfg.httpMaximumConnectionsPerHost = 6
        return URLSession(configuration: cfg)
    }()

    private static let healthSession: URLSession = {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.timeoutIntervalForRequest = 4
        cfg.timeoutIntervalForResource = 4
        cfg.waitsForConnectivity = false
        cfg.httpMaximumConnectionsPerHost = 2
        return URLSession(configuration: cfg)
    }()

    private static let optionalSession: URLSession = {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.timeoutIntervalForRequest = 15
        cfg.timeoutIntervalForResource = 30
        cfg.httpMaximumConnectionsPerHost = 12
        return URLSession(configuration: cfg)
    }()

    private init() {
        #if DEBUG
        // Debug 地址优先级：PP_BASE_URL > 已保存地址（但旧 .42 一律丢弃）> 平台默认。
        // 模拟器默认 127.0.0.1；真机默认 Mac mDNS（hejiedeMacBook-Air.local）。
        // 不再静默回退 192.168.1.42；真机失败时由离线卡明确提示设置 PP_BASE_URL。
        configurationError = nil
        let env = ProcessInfo.processInfo.environment
        let fallback = Self.localDefaultBaseURL
        if let legacy = UserDefaults.standard.string(forKey: "pp.base_url"),
           legacy.contains(Self.legacyLANHost) {
            UserDefaults.standard.removeObject(forKey: "pp.base_url")
        }
        let saved = UserDefaults.standard.string(forKey: "pp.base_url")
        baseURL = URL(string: saved ?? "") ?? fallback
        // 自动化测试入口（仅 Debug）：UI Test 用独立 device id + 指定服务端地址，保证每次干净账号。
        if let b = env["PP_BASE_URL"], let u = URL(string: b) { baseURL = u }
        // r66-qa：QA 强制清登录态（仅 Debug）。Keychain 里的 token 可能已被服务端作废
        // （换密钥 / 清库 / 过期），旧逻辑只看 token 是否存在，会带着死 token 进首页，
        // 首页严格鉴权接口全部 401「请先登录」。此开关用于复现/验收「清 token 后重新设备登录」。
        if env["PP_RESET_AUTH"] == "1" {
            Keychain.delete("pp.access")
            Keychain.delete("pp.refresh")
            UserDefaults.standard.removeObject(forKey: "pp.account_mode")
            NSLog("PP_BOOT_AUTH reset=1")
        }
        if let id = env["PP_DEVICE_ID"], !id.isEmpty {
            // 自动化：强制干净账号（清 token / 模式缓存 / 设备号）
            Keychain.delete("pp.access")
            Keychain.delete("pp.refresh")
            UserDefaults.standard.removeObject(forKey: "pp.account_mode")
            UserDefaults.standard.set(id, forKey: "pp.device_id")
        }
        #else
        // Release 唯一来源：Info.plist 的 PPAPIBaseURL（生产：https://www.notetooffer.com）。
        // 不读 UserDefaults("pp.base_url")——避免把开发机上的局域网地址带进生产包。
        let raw = (Bundle.main.object(forInfoDictionaryKey: "PPAPIBaseURL") as? String ?? "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        if raw.isEmpty {
            baseURL = URL(string: "https://api.invalid")!
            configurationError = L10n("Backend address not configured: PPAPIBaseURL of Info.plist is empty. The production HTTPS domain name must be filled in before going online; the App will not fall back to the LAN test address.")
        } else if let url = URL(string: raw), let scheme = url.scheme?.lowercased(),
                  let host = url.host, !host.isEmpty {
            baseURL = url
            if scheme != "https" {
                configurationError = L10n("The backend address must be HTTPS: PPAPIBaseURL = \"{0}\" of Info.plist. Release does not allow clear text HTTP or LAN addresses.", raw)
            } else if host.lowercased().hasSuffix(".example") || host.lowercased() == "example.com" {
                configurationError = L10n("The backend address is still a placeholder domain name: Info.plist's PPAPIBaseURL = \"{0}\" has not been replaced with the real production HTTPS domain name.", raw)
            } else {
                configurationError = nil
            }
        } else {
            baseURL = URL(string: "https://api.invalid")!
            configurationError = L10n("Invalid backend address: PPAPIBaseURL = \"{0}\" in Info.plist is not a legal http(s) address.", raw)
        }
        #endif
        accessToken = Keychain.get("pp.access")
        refreshToken = Keychain.get("pp.refresh")
    }

    var isSignedIn: Bool { accessToken != nil }

    /// r66-qa 启动门鉴权自检：Keychain 里的 token 存在 ≠ 有效。
    /// 服务端换密钥 / 清库 / token 过期后，旧逻辑会带着死 token 直接进首页，
    /// 首页 /api/home/status、/api/invite/status 等严格鉴权接口全部 401「请先登录」。
    /// 只把「服务端明确 401」判为失效；网络错误判不可达（保留本地登录态，离线不误清）。
    enum SessionCheck { case valid, invalid, unreachable }

    func checkSession(timeout: TimeInterval = 2.5) async -> SessionCheck {
        struct MeBox: Decodable { let id: String }
        // allowsRefresh=false：死 token 不再等 refresh（refresh 也可能 30s），保证启动门 8s 预算。
        let r: APIResult<MeBox> = await request("GET", "/api/me", timeout: timeout,
                                                allowsRefresh: false)
        switch r {
        case .ok: return .valid
        case .fail(let e):
            return e.code == "UNAUTHORIZED" ? .invalid : .unreachable
        }
    }

    /// 设备号（首启生成一次，永久保存；服务端 v3.9.6 凭它免注册直连）
    var deviceID: String {
        if let id = UserDefaults.standard.string(forKey: "pp.device_id") { return id }
        let id = UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased()
        UserDefaults.standard.set(id, forKey: "pp.device_id")
        return id
    }

    // MARK: 请求核心

    /// v5.0 hotfix（2026-11-08 实机走查）：path 携带 query（?a=b）时必须显式拆分——
    /// appendingPathComponent 在本 OS 上会把 "?" 编码为 %3F 塞进路径（rtLive?cursor=、
    /// me/actions?limit= 等全部 404——「评议中断」横幅常驻的根因）。
    /// v5.0.1 加固（2026-11-08 二次实机复现）：
    /// ① 用 URLComponents(url: baseURL) 保留 base 的 path/用户信息，不再手拼 scheme/host；
    /// ② query 逐项 URLQueryItem 编码（percentEncodedQuery 直接赋值遇到中文/空格会 **FatalError**，
    ///    原实现 `comps.url ?? fallback` 根本走不到 fallback）；
    /// ③ 任何异常都退回 baseURL.appendingPathComponent（至少不崩），并在 DEBUG 下打印，便于现场定位。
    private func requestURL(_ path: String) -> URL {
        var comps = URLComponents(url: baseURL, resolvingAgainstBaseURL: false) ?? URLComponents()
        comps.scheme = baseURL.scheme
        comps.host = baseURL.host
        comps.port = baseURL.port
        comps.user = baseURL.user
        comps.password = baseURL.password

        let basePath = baseURL.path.hasSuffix("/") ? String(baseURL.path.dropLast()) : baseURL.path
        var rawPath = path
        var rawQuery: String?
        if let qi = rawPath.firstIndex(of: "?") {
            rawQuery = String(rawPath[rawPath.index(after: qi)...])
            rawPath = String(rawPath[..<qi])
        }
        if rawPath.isEmpty { rawPath = "/" }
        if !rawPath.hasPrefix("/") { rawPath = "/" + rawPath }
        comps.path = basePath + rawPath

        if let q = rawQuery, !q.isEmpty {
            // 调用方传的是「未编码」值（cursor/task_id/中文参数）；先按 & 与首个 = 拆分，
            // 若调用方已手工 percent-encode 则先解码再交给 URLQueryItem 统一编码（防双重编码）。
            comps.queryItems = q.split(separator: "&", omittingEmptySubsequences: true).map { item in
                let pair = item.split(separator: "=", maxSplits: 1, omittingEmptySubsequences: false)
                let name = String(pair[0]).removingPercentEncoding ?? String(pair[0])
                let rawValue = pair.count > 1 ? String(pair[1]) : ""
                let value = rawValue.removingPercentEncoding ?? rawValue
                return URLQueryItem(name: name, value: value)
            }
        } else {
            comps.query = nil
        }
        if let url = comps.url { return url }
        #if DEBUG
        print(L10n("[APIClient] URL construction failed, returning appendingPathComponent: {0} (base={1})", path, baseURL.absoluteString))
        #endif
        return baseURL.appendingPathComponent(path)
    }

    /// - Parameter timeout: r24 首页分区超时用；nil = 沿用全局 30s（不缩短其它页面的默认网络预算）。
    /// - Parameter lane: 首页专用连接池（.core / .optional）；默认 .standard 行为不变。
    /// - Parameter allowsRefresh: 401 时是否尝试 refresh 一次（启动门自检用 false，避免被 refresh 拖住）。
    @discardableResult
    func request<T: Decodable>(_ method: String, _ path: String, body: [String: Any]? = nil, auth: Bool = true, etag: String? = nil, timeout: TimeInterval? = nil, lane: RequestLane = .standard, allowsRefresh: Bool = true) async -> APIResult<T> {
        if let configurationError {
            return .fail(APIError(code: "CONFIG", message: configurationError))
        }
        var req = URLRequest(url: requestURL(path))
        req.httpMethod = method
        req.timeoutInterval = timeout ?? 30
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        if let etag { req.setValue(etag, forHTTPHeaderField: "If-None-Match") }
        if auth, let token = accessToken {
            req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        // v3.9.12：软鉴权配套——带上设备号，服务端免 token 也能归到同一账号
        if auth {
            req.setValue(deviceID, forHTTPHeaderField: "X-Device-ID")
        }
        if let body {
            req.httpBody = try? JSONSerialization.data(withJSONObject: body)
        }
        do {
            let session: URLSession
            switch lane {
            case .standard: session = URLSession.shared
            case .core: session = Self.coreSession
            case .optional: session = Self.optionalSession
            }
            let (data, resp) = try await session.data(for: req)
            guard let http = resp as? HTTPURLResponse else {
                return .fail(APIError(code: "NETWORK", message: L10n("No response")))
            }
            // v3.9.12：服务端软鉴权下发的 token 对（X-PP-Set-Tokens）——收到即存，后续请求同账号
            if auth, let setTokens = http.value(forHTTPHeaderField: "X-PP-Set-Tokens"),
               let td = setTokens.data(using: .utf8),
               let pair = try? JSONDecoder().decode(TokenPair.self, from: td) {
                accessToken = pair.access_token
                refreshToken = pair.refresh_token
                Keychain.set("pp.access", pair.access_token)
                Keychain.set("pp.refresh", pair.refresh_token)
            }
            if http.statusCode == 304 {
                return .fail(APIError(code: "NOT_MODIFIED", message: "304"))
            }
            // 401 → refresh 一次重放（启动门自检传 allowsRefresh=false：死 token 立即判失效，不等 refresh）
            if http.statusCode == 401 && auth && allowsRefresh && refreshToken != nil {
                if await refreshTokens() {
                    return await request(method, path, body: body, auth: auth, etag: etag, timeout: timeout, lane: lane,
                                         allowsRefresh: allowsRefresh)
                }
                return .fail(APIError(code: "UNAUTHORIZED", message: L10n("Login has expired, please log in again")))
            }
            guard let env = try? decoder.decode(Envelope<T>.self, from: data) else {
                return .fail(APIError(code: "BAD_ENVELOPE", message: String(data: data.prefix(120), encoding: .utf8) ?? L10n("Response is illegal")))
            }
            if env.ok, let d = env.data {
                return .ok(d)
            }
            return .fail(APIError(code: env.errorCode ?? "UNKNOWN", message: env.message ?? L10n("Unknown error")))
        } catch {
            if let urlError = error as? URLError, urlError.code == .timedOut {
                return .fail(APIError(code: "NETWORK", message: L10n("Request timeout ({0} seconds)", Int(timeout ?? 30))))
            }
            return .fail(APIError(code: "NETWORK", message: L10n("Unable to connect to server ({0})", baseURL.host ?? "?")))
        }
    }

    // MARK: r126 只关心成败的写操作（服务端成功只回 {"ok":true}，没有 data）

    /// 与 request<T> 相同的鉴权/刷新/错误语义，但成功不要求 data 字段。
    /// 用于 DELETE /api/account 这类 `{ok:true}` 端点，避免 Envelope<T> 因 data 缺失被误判失败。
    func requestVoid(_ method: String, _ path: String, body: [String: Any]? = nil,
                     timeout: TimeInterval? = nil) async -> APIResult<Void> {
        if let configurationError {
            return .fail(APIError(code: "CONFIG", message: configurationError))
        }
        var req = URLRequest(url: requestURL(path))
        req.httpMethod = method
        req.timeoutInterval = timeout ?? 30
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        if let token = accessToken {
            req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        req.setValue(deviceID, forHTTPHeaderField: "X-Device-ID")
        if let body, let data = try? JSONSerialization.data(withJSONObject: body) {
            req.httpBody = data
        }
        do {
            let (data, resp) = try await URLSession.shared.data(for: req)
            guard let http = resp as? HTTPURLResponse else {
                return .fail(APIError(code: "NETWORK", message: L10n("No response")))
            }
            if http.statusCode == 401, refreshToken != nil {
                if await refreshTokens() {
                    return await requestVoid(method, path, body: body, timeout: timeout)
                }
                return .fail(APIError(code: "UNAUTHORIZED", message: L10n("Login has expired, please log in again")))
            }
            guard (200..<300).contains(http.statusCode) else {
                struct ErrBox: Decodable { let error_code: String?; let message: String? }
                if let box = try? decoder.decode(ErrBox.self, from: data), let msg = box.message {
                    return .fail(APIError(code: box.error_code ?? "HTTP_\(http.statusCode)", message: msg))
                }
                return .fail(APIError(code: "HTTP_\(http.statusCode)", message: L10n("Request failed ({0})", http.statusCode)))
            }
            // 2xx：接受 {"ok":true} 或 {"ok":true,"data":...}；显式 ok=false 仍按错误处理。
            if let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
               let ok = obj["ok"] as? Bool, ok == false {
                return .fail(APIError(code: obj["error_code"] as? String ?? "UNKNOWN",
                                      message: obj["message"] as? String ?? L10n("Unknown error")))
            }
            return .ok(())
        } catch {
            if let urlError = error as? URLError, urlError.code == .timedOut {
                return .fail(APIError(code: "NETWORK", message: L10n("Request timeout ({0} seconds)", Int(timeout ?? 30))))
            }
            return .fail(APIError(code: "NETWORK", message: L10n("Unable to connect to server ({0})", baseURL.host ?? "?")))
        }
    }

    // MARK: 二进制下载（v7.1 r12：简历导出 PDF/DOCX —— 带 Bearer 头，错误按信封解析）

    /// 带鉴权下载裸文件（不是 JSON 信封）；filename 从 Content-Disposition 读取。
    func download(_ path: String) async -> APIResult<DownloadedFile> {
        if let configurationError {
            return .fail(APIError(code: "CONFIG", message: configurationError))
        }
        var req = URLRequest(url: requestURL(path))
        req.httpMethod = "GET"
        req.timeoutInterval = 60
        if let token = accessToken {
            req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        req.setValue(deviceID, forHTTPHeaderField: "X-Device-ID")
        do {
            let (data, resp) = try await URLSession.shared.data(for: req)
            guard let http = resp as? HTTPURLResponse else {
                return .fail(APIError(code: "NETWORK", message: L10n("No response")))
            }
            if http.statusCode == 401 && refreshToken != nil {
                if await refreshTokens() {
                    return await download(path)
                }
                return .fail(APIError(code: "UNAUTHORIZED", message: L10n("Login has expired, please log in again")))
            }
            guard http.statusCode == 200 else {
                struct ErrBox: Decodable { let error_code: String?; let message: String? }
                if let box = try? decoder.decode(ErrBox.self, from: data), let msg = box.message {
                    return .fail(APIError(code: box.error_code ?? "HTTP_\(http.statusCode)", message: msg))
                }
                return .fail(APIError(code: "HTTP_\(http.statusCode)", message: L10n("Download failed ({0})", http.statusCode)))
            }
            let dispo = http.value(forHTTPHeaderField: "Content-Disposition") ?? ""
            let filename = Self.filename(fromContentDisposition: dispo) ?? "resume.bin"
            let type = http.value(forHTTPHeaderField: "Content-Type") ?? "application/octet-stream"
            // r45e：导出时服务端会告诉客户端 master 缺哪些联系方式（DOCX 留占位、PDF 省略）。
            let missing = (http.value(forHTTPHeaderField: "X-PP-Missing-Fields") ?? "")
                .split(separator: ",")
                .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
                .filter { !$0.isEmpty }
            return .ok(DownloadedFile(data: data, filename: filename, contentType: type,
                                      missingFields: missing))
        } catch {
            return .fail(APIError(code: "NETWORK", message: L10n("Unable to connect to server ({0})", baseURL.host ?? "?")))
        }
    }

    /// 解析 `attachment; filename="xxx.pdf"`（兼容无引号）。
    static func filename(fromContentDisposition value: String) -> String? {
        for part in value.split(separator: ";") {
            let item = part.trimmingCharacters(in: .whitespaces)
            guard item.lowercased().hasPrefix("filename=") else { continue }
            var name = String(item.dropFirst("filename=".count)).trimmingCharacters(in: .whitespaces)
            if name.hasPrefix("\""), name.hasSuffix("\""), name.count >= 2 {
                name = String(name.dropFirst().dropLast())
            }
            if !name.isEmpty { return name }
        }
        return nil
    }

    // MARK: 鉴权

    struct TokensBox: Decodable {        let tokens: TokenPair
        let account: Account?
    }
    struct TokenPair: Codable {
        let access_token: String
        let refresh_token: String
    }

    // v3.9.6：注册后置——登录/注册/设备直连/绑邮箱全部返回真实错误文案（nil=成功）

    /// 设备号直连（首启免注册）：成功静默建号，失败说明服务端过老（< v3.9.6）
    @discardableResult
    func deviceLogin(timeout: TimeInterval = 5) async -> String? {
        // 启动门专用：默认 5s；不能让 30s 默认超时把 BootSplash 拖成「一直在读」。
        let r: APIResult<TokensBox> = await request("POST", "/api/auth/device",
            body: ["device_id": deviceID, "device": deviceName()], auth: false, timeout: timeout)
        return applyTokens(r)
    }

    @discardableResult
    func register(email: String, password: String) async -> String? {
        let r: APIResult<TokensBox> = await request("POST", "/api/auth/register", body: ["email": email, "password": password], auth: false)
        return applyTokens(r)
    }

    @discardableResult
    func login(email: String, password: String) async -> String? {
        let r: APIResult<TokensBox> = await request("POST", "/api/auth/login", body: ["email": email, "password": password], auth: false)
        return applyTokens(r)
    }

    /// 登录但保留错误码：EMAIL_NOT_VERIFIED 需要走邮箱验证步骤。
    func loginResult(email: String, password: String) async -> APIResult<Void> {
        let r: APIResult<TokensBox> = await request("POST", "/api/auth/login", body: ["email": email, "password": password], auth: false)
        if case .ok(let box) = r {
            applyTokens(.ok(box))
            return .ok(())
        }
        if case .fail(let e) = r { return .fail(e) }
        return .fail(APIError(code: "UNKNOWN", message: L10n("Connection failed, please try again later")))
    }

    // MARK: - r72 面试简历来源

    /// 面试页粘贴简历 → 解析并落 resume_history（服务端定 source=interview_paste）。
    func createInterviewResume(text: String, position: String, directionID: String) async -> APIResult<InterviewResumeBox> {
        var body: [String: Any] = ["text": text]
        if !position.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            body["position"] = position
        }
        if !directionID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            body["direction_id"] = directionID
        }
        return await request("POST", "/api/interview/resumes", body: body)
    }

    /// 面试页上传 PDF/DOCX/TXT → 解析并落 resume_history（服务端定 source=interview_upload）。
    func uploadInterviewResume(fileName: String, mimeType: String, data: Data,
                               position: String, directionID: String) async -> APIResult<InterviewResumeBox> {
        var fields: [String: String] = [:]
        if !position.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            fields["position"] = position
        }
        if !directionID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            fields["direction_id"] = directionID
        }
        return await postMultipart("/api/interview/resumes", fileField: "file",
                                   fileName: fileName, mimeType: mimeType, fileData: data,
                                   fields: fields)
    }

    /// 本机账户绑邮箱（原地升级：同 account_id，资产全保留）；nil=成功
    @discardableResult
    func bindEmail(email: String, password: String) async -> String? {
        struct MeBox: Decodable { let id: String? }
        let r: APIResult<MeBox> = await request("POST", "/api/auth/bind", body: ["email": email, "password": password])
        if case .ok = r { return nil }
        return authMessage(r)
    }

    /// 注册请求的 device 字段（与设备直连同名格式）。
    var deviceLabel: String { deviceName() }

    struct SendCodeBox: Decodable {
        let sent: Bool?
        let expires_in: Int?
        let delivery: String?
    }
    struct UsernameCheckBox: Decodable {
        let available: Bool
        let reason: String?
    }

    func sendEmailCode(email: String, purpose: String) async -> APIResult<SendCodeBox> {
        await request("POST", "/api/auth/email/send-code", body: ["email": email, "purpose": purpose], auth: false)
    }

    func checkUsername(_ username: String) async -> APIResult<UsernameCheckBox> {
        let enc = username.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? username
        return await request("GET", "/api/auth/check-username?u=\(enc)", auth: false)
    }

    /// 新设备注册（验证码 + 用户名 + 密码 + device）。
    func registerEmail(email: String, code: String, username: String, password: String) async -> APIResult<Void> {
        let r: APIResult<TokensBox> = await request("POST", "/api/auth/register", body: [
            "email": email, "code": code, "username": username,
            "password": password, "device": deviceName()
        ], auth: false)
        if case .ok(let box) = r {
            applyTokens(.ok(box))
            return .ok(())
        }
        if case .fail(let e) = r { return .fail(e) }
        return .fail(APIError(code: "UNKNOWN", message: L10n("Connection failed, please try again later")))
    }

    /// 设备匿名账号原地绑定邮箱（验证码 + 用户名 + 密码）。
    func bindEmailCode(email: String, code: String, username: String, password: String) async -> APIResult<Void> {
        let r: APIResult<TokensBox> = await request("POST", "/api/auth/bind", body: [
            "email": email, "code": code, "username": username, "password": password
        ])
        if case .ok(let box) = r {
            applyTokens(.ok(box))
            return .ok(())
        }
        if case .fail(let e) = r { return .fail(e) }
        return .fail(APIError(code: "UNKNOWN", message: L10n("Connection failed, please try again later")))
    }

    private func deviceName() -> String {
        #if canImport(UIKit)
        return "\(UIDevice.current.model) · iOS \(UIDevice.current.systemVersion)"
        #else
        return "macOS"
        #endif
    }

    /// 统一落 token；返回 nil=成功，非 nil=给用户看的错误文案
    private func applyTokens(_ r: APIResult<TokensBox>) -> String? {
        if case .ok(let box) = r {
            accessToken = box.tokens.access_token
            refreshToken = box.tokens.refresh_token
            Keychain.set("pp.access", box.tokens.access_token)
            Keychain.set("pp.refresh", box.tokens.refresh_token)
            return nil
        }
        return authMessage(r)
    }

    private func authMessage<T>(_ r: APIResult<T>) -> String? {
        if case .fail(let e) = r { return e.message.isEmpty ? L10n("Connection failed, please try again later") : e.message }
        return L10n("Connection failed, please try again later")
    }

    // MARK: 启动门地址探测（v3.9.6 真机直连）

    /// 当前地址是否可达（2 秒短超时，不发 token）
    func healthProbe(_ url: URL) async -> Bool {
        var req = URLRequest(url: url.appendingPathComponent("api/health"))
        req.timeoutInterval = 4
        req.cachePolicy = .reloadIgnoringLocalCacheData
        let session = Self.healthSession
        // 4s 硬截止：DNS/mDNS 解析可能不遵守 URLRequest timeout，用它兜住启动门；
        // 允许 2s 的慢响应通过，仍由外层 8s 总预算兜底。
        return await withTaskGroup(of: Bool.self) { group in
            group.addTask {
                do {
                    let (data, resp) = try await session.data(for: req)
                    guard let http = resp as? HTTPURLResponse, http.statusCode == 200,
                          let s = String(data: data, encoding: .utf8), s.contains("\"ok\":true") else { return false }
                    return true
                } catch { return false }
            }
            group.addTask {
                try? await Task.sleep(nanoseconds: 4_000_000_000)
                return false
            }
            let first = await group.next() ?? false
            group.cancelAll()
            return first
        }
    }

    /// Debug 设置页：清掉旧地址并回到平台默认（模拟器回环 / 真机 Mac mDNS）。
    #if DEBUG
    func resetDebugBaseURL() {
        UserDefaults.standard.removeObject(forKey: "pp.base_url")
        baseURL = Self.localDefaultBaseURL
    }
    #endif

    /// 探测回退链：当前地址不通时依次试平台默认；不再使用 192.168.1.42。
    /// 返回是否有任一地址可达（false = 离线卡）。
    /// v5.0 hotfix：模拟器优先 127.0.0.1（本机回环不随 Wi-Fi/网段抖动——2026-11-08 实机走查中
    /// LAN IP 路径抖动曾致轮询断档 141s 触发「评议中断」）；真机仍优先固定 LAN IP。
    @discardableResult
    func resolveBaseURL() async -> Bool {
        #if DEBUG
        // 显式 PP_BASE_URL 优先且只探测它：避免测试/真机指定地址失败后悄悄连到别的旧地址。
        if let forced = ProcessInfo.processInfo.environment["PP_BASE_URL"],
           let u = URL(string: forced) {
            return await healthProbe(u)
        }
        let fallback = Self.localDefaultBaseURL
        var candidates = [baseURL]
        if fallback.absoluteString != baseURL.absoluteString { candidates.append(fallback) }
        for u in candidates where !u.absoluteString.contains(Self.legacyLANHost) {
            if await healthProbe(u) {
                if u.absoluteString != baseURL.absoluteString {
                    UserDefaults.standard.set(u.absoluteString, forKey: "pp.base_url")
                    baseURL = u
                }
                return true
            }
        }
        return false
        #else
        // Release：只探测 Info.plist 配置的生产地址；配置错误直接失败（由启动门解释），
        // 不做 192.168 / 127.0.0.1 的局域网回退。
        guard configurationError == nil else { return false }
        return await healthProbe(baseURL)
        #endif
    }

    private func refreshTokens() async -> Bool {
        // 并发 401：后来者等待在途 refresh 的同一结果——旧 refreshing 布尔会把后来者直接判
        // 失败，首个 refresh 明明成功、第二个请求却报「登录已过期」
        if let inflight = refreshTask { return await inflight.value }
        guard let refresh = refreshToken else { return false }
        let task = Task<Bool, Never> { [weak self] in
            guard let self else { return false }
            struct RefreshBox: Decodable { let tokens: TokenPair }
            let r: APIResult<RefreshBox> = await self.request("POST", "/api/auth/refresh", body: ["refresh_token": refresh], auth: false)
            if case .ok(let box) = r {
                self.accessToken = box.tokens.access_token
                self.refreshToken = box.tokens.refresh_token
                Keychain.set("pp.access", box.tokens.access_token)
                Keychain.set("pp.refresh", box.tokens.refresh_token)
                return true
            }
            self.logoutLocal()
            return false
        }
        refreshTask = task
        let ok = await task.value
        refreshTask = nil
        return ok
    }

    func logout() async {
        struct Nothing: Decodable {}
        let _: APIResult<Nothing> = await request("POST", "/api/auth/logout", body: [:])
        logoutLocal()
    }

    func logoutLocal() {
        accessToken = nil
        refreshToken = nil
        Keychain.delete("pp.access")
        Keychain.delete("pp.refresh")
    }

    // MARK: multipart 上传（v3.9 云轨作答音频：/answer-audio；信封纪律与 request 同源）

    @discardableResult
    func postMultipart<T: Decodable>(_ path: String, fileField: String, fileName: String,
                                      mimeType: String, fileData: Data, fields: [String: String],
                                      auth: Bool = true, timeout: TimeInterval = 60) async -> APIResult<T> {
        if let configurationError {
            return .fail(APIError(code: "CONFIG", message: configurationError))
        }
        let boundary = "pp-\(UUID().uuidString)"
        var req = URLRequest(url: requestURL(path)) // v5.0：query 安全构建（同 request）
        req.httpMethod = "POST"
        req.timeoutInterval = timeout
        req.setValue("multipart/form-data; boundary=\(boundary)", forHTTPHeaderField: "Content-Type")
        if auth, let token = accessToken {
            req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        var body = Data()
        func append(_ s: String) { body.append(s.data(using: .utf8) ?? Data()) }
        for (k, v) in fields {
            append("--\(boundary)\r\nContent-Disposition: form-data; name=\"\(k)\"\r\n\r\n\(v)\r\n")
        }
        append("--\(boundary)\r\nContent-Disposition: form-data; name=\"\(fileField)\"; filename=\"\(fileName)\"\r\nContent-Type: \(mimeType)\r\n\r\n")
        body.append(fileData)
        append("\r\n--\(boundary)--\r\n")
        req.httpBody = body
        do {
            let (data, resp) = try await URLSession.shared.data(for: req)
            guard let http = resp as? HTTPURLResponse else {
                return .fail(APIError(code: "NETWORK", message: L10n("No response")))
            }
            if http.statusCode == 401 && auth && refreshToken != nil {
                if await refreshTokens() {
                    return await postMultipart(path, fileField: fileField, fileName: fileName,
                                               mimeType: mimeType, fileData: fileData, fields: fields)
                }
                return .fail(APIError(code: "UNAUTHORIZED", message: L10n("Login has expired, please log in again")))
            }
            guard let env = try? decoder.decode(Envelope<T>.self, from: data) else {
                return .fail(APIError(code: "BAD_ENVELOPE", message: String(data: data.prefix(120), encoding: .utf8) ?? L10n("Response is illegal")))
            }
            if env.ok, let d = env.data {
                return .ok(d)
            }
            return .fail(APIError(code: env.errorCode ?? "UNKNOWN", message: env.message ?? L10n("Unknown error")))
        } catch {
            return .fail(APIError(code: "NETWORK", message: L10n("Unable to connect to server ({0})", baseURL.host ?? "?")))
        }
    }

    // MARK: r127 推广中心（允许顶层 payload 或 {ok,data} 信封；多图 multipart）

    /// 宽容请求：先按 `{ok,data}` 信封取 data，再按顶层对象解码。
    /// 推广中心契约里的响应可能直接是 `{"invite_code":...}` / `{"ok":true,"status":...}`，
    /// 与旧端点统一信封不同；这里两种都接受（非 2xx 仍按 error_code/message 报错）。
    func requestTolerant<T: Decodable>(_ method: String, _ path: String, body: [String: Any]? = nil,
                                       timeout: TimeInterval? = nil) async -> APIResult<T> {
        if let configurationError {
            return .fail(APIError(code: "CONFIG", message: configurationError))
        }
        var req = URLRequest(url: requestURL(path))
        req.httpMethod = method
        req.timeoutInterval = timeout ?? 30
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        if let token = accessToken { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
        req.setValue(deviceID, forHTTPHeaderField: "X-Device-ID")
        if let body { req.httpBody = try? JSONSerialization.data(withJSONObject: body) }
        do {
            let (data, resp) = try await URLSession.shared.data(for: req)
            guard let http = resp as? HTTPURLResponse else {
                return .fail(APIError(code: "NETWORK", message: L10n("No response")))
            }
            if http.statusCode == 401, refreshToken != nil {
                if await refreshTokens() {
                    return await requestTolerant(method, path, body: body, timeout: timeout)
                }
                return .fail(APIError(code: "UNAUTHORIZED", message: L10n("Login has expired, please log in again")))
            }
            guard (200..<300).contains(http.statusCode) else {
                return errorResult(from: data, status: http.statusCode)
            }
            return decodeTolerant(T.self, from: data)
        } catch {
            if let urlError = error as? URLError, urlError.code == .timedOut {
                return .fail(APIError(code: "NETWORK", message: L10n("Request timeout ({0} seconds)", Int(timeout ?? 30))))
            }
            return .fail(APIError(code: "NETWORK", message: L10n("Unable to connect to server ({0})", baseURL.host ?? "?")))
        }
    }

    /// 多图 multipart（推广中心发帖截图 1–6 张，字段名 images[]）。
    func postMultipartImages<T: Decodable>(_ path: String, field: String = "images[]",
                                           images: [Data], fields: [String: String],
                                           timeout: TimeInterval = 180) async -> APIResult<T> {
        if let configurationError {
            return .fail(APIError(code: "CONFIG", message: configurationError))
        }
        let boundary = "pp-\(UUID().uuidString)"
        var req = URLRequest(url: requestURL(path))
        req.httpMethod = "POST"
        req.timeoutInterval = timeout
        req.setValue("multipart/form-data; boundary=\(boundary)", forHTTPHeaderField: "Content-Type")
        if let token = accessToken { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
        req.setValue(deviceID, forHTTPHeaderField: "X-Device-ID")
        var body = Data()
        func append(_ s: String) { body.append(s.data(using: .utf8) ?? Data()) }
        for (k, v) in fields {
            append("--\(boundary)\r\nContent-Disposition: form-data; name=\"\(k)\"\r\n\r\n\(v)\r\n")
        }
        for (i, data) in images.enumerated() {
            append("--\(boundary)\r\nContent-Disposition: form-data; name=\"\(field)\"; filename=\"post-\(i + 1).jpg\"\r\nContent-Type: image/jpeg\r\n\r\n")
            body.append(data)
            append("\r\n")
        }
        append("--\(boundary)--\r\n")
        req.httpBody = body
        do {
            let (data, resp) = try await URLSession.shared.data(for: req)
            guard let http = resp as? HTTPURLResponse else {
                return .fail(APIError(code: "NETWORK", message: L10n("No response")))
            }
            if http.statusCode == 401, refreshToken != nil {
                if await refreshTokens() {
                    return await postMultipartImages(path, field: field, images: images, fields: fields, timeout: timeout)
                }
                return .fail(APIError(code: "UNAUTHORIZED", message: L10n("Login has expired, please log in again")))
            }
            guard (200..<300).contains(http.statusCode) else {
                return errorResult(from: data, status: http.statusCode)
            }
            return decodeTolerant(T.self, from: data)
        } catch {
            if let urlError = error as? URLError, urlError.code == .timedOut {
                return .fail(APIError(code: "NETWORK", message: L10n("Request timeout ({0} seconds)", Int(timeout))))
            }
            return .fail(APIError(code: "NETWORK", message: L10n("Unable to connect to server ({0})", baseURL.host ?? "?")))
        }
    }

    private func errorResult<T>(from data: Data, status: Int) -> APIResult<T> {
        if let box = try? decoder.decode(PPErrorBox.self, from: data), let msg = box.message {
            return .fail(APIError(code: box.error_code ?? "HTTP_\(status)", message: msg))
        }
        return .fail(APIError(code: "HTTP_\(status)", message: L10n("Request failed ({0})", status)))
    }

    /// 先信封、后顶层对象；非 ok 信封直接当错误。
    private func decodeTolerant<T: Decodable>(_ type: T.Type, from data: Data) -> APIResult<T> {
        if let env = try? decoder.decode(Envelope<T>.self, from: data), !env.ok {
            return .fail(APIError(code: env.errorCode ?? "UNKNOWN", message: env.message ?? L10n("Unknown error")))
        }
        if let env = try? decoder.decode(Envelope<T>.self, from: data), env.ok, let d = env.data {
            return .ok(d)
        }
        if let direct = try? decoder.decode(T.self, from: data) {
            return .ok(direct)
        }
        return .fail(APIError(code: "BAD_ENVELOPE", message: String(data: data.prefix(120), encoding: .utf8) ?? L10n("Response is illegal")))
    }

    // MARK: 音频 URL 与原始拉取（TTS 三件套是裸文件/裸 JSON，不走信封）

    func audioURL(_ path: String) -> URL { baseURL.appendingPathComponent(path) }

    /// 拉取裸数据（wav 二进制 / tl、vis 裸 JSON）
    func fetchRaw(_ path: String) async -> Data? {
        do {
            let (data, resp) = try await URLSession.shared.data(from: audioURL(path))
            guard (resp as? HTTPURLResponse)?.statusCode == 200 else { return nil }
            return data
        } catch { return nil }
    }

    /// 拉取并解码裸 JSON（timeline v1 等）
    func fetchDecoded<T: Decodable>(_ path: String, as type: T.Type) async -> T? {
        guard let data = await fetchRaw(path) else { return nil }
        return try? decoder.decode(T.self, from: data)
    }
}

// MARK: - Keychain（真钥匙串：kSecClassGenericPassword + ThisDeviceOnly——
// token 不再明文落 UserDefaults、不随 iTunes/iCloud 备份导出。老版本 kc.* 明文键
// 首读自动迁入钥匙串后清除。）

enum Keychain {
    private static let service = "com.pivotpath.tokens"

    @discardableResult
    static func set(_ key: String, _ value: String) -> OSStatus {
        let data = Data(value.utf8)
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: key,
        ]
        let existing = SecItemCopyMatching(query as CFDictionary, nil)
        if existing == errSecSuccess {
            return SecItemUpdate(query as CFDictionary, [kSecValueData as String: data] as CFDictionary)
        }
        var add = query
        add[kSecValueData as String] = data
        add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        return SecItemAdd(add as CFDictionary, nil)
    }

    static func get(_ key: String) -> String? {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: key,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne,
        ]
        var item: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &item)
        if status == errSecSuccess, let d = item as? Data, let s = String(data: d, encoding: .utf8) {
            return s
        }
        return migrateLegacy(key)
    }

    static func delete(_ key: String) {
        SecItemDelete([
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: key,
        ] as CFDictionary)
    }

    /// 旧版迁移：token 曾明文存 UserDefaults（kc.* 键）——迁入钥匙串成功才清除明文；
    /// 钥匙串不可用时保留明文兜底（本会话可用，下次启动重试迁移）
    private static func migrateLegacy(_ key: String) -> String? {
        let legacyKey = "kc.\(key)"
        guard let d = UserDefaults.standard.data(forKey: legacyKey),
              let value = String(data: d, encoding: .utf8) else { return nil }
        if set(key, value) == errSecSuccess {
            UserDefaults.standard.removeObject(forKey: legacyKey)
        }
        return value
    }
}
