// VisemeAvatarView.swift — A7 数字人头像：底图 + 嘴部关键帧整图换帧 + 微动效。
//
// 资产（随包分发 PortraitPack/）：mei.jpg 底图 + mei_f0-f6.jpg 嘴部帧 + mei.json manifest。
// 帧重映射：timeline 引用 canonical 15 帧空间 id；A7 包只实现 7 帧，
// 未实现的 id 按 open 轴最近锚点重映射（与 web 前端 KF_LOCAL 表同源）；未知 id 保持当前帧。
import SwiftUI
import UIKit

struct VisemeAvatarView: View {
    /// 当前 canonical 帧 id（由 TTSTriplePlayer 驱动）
    let frame: String
    var size: CGFloat = 220

    @State private var breathe = false

    var body: some View {
        ZStack {
            portrait("mei")
            portrait("mei_f\(VisemeAvatarView.remap(frame))")
                .id(frame)
                .transition(.opacity)
        }
        .frame(width: size, height: size)
        .clipShape(RoundedRectangle(cornerRadius: size * 0.18, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: size * 0.18, style: .continuous)
            .stroke(PP.accent.opacity(0.25), lineWidth: 1))
        .scaleEffect(breathe ? 1.006 : 0.996) // 呼吸微动效（§5.2 建议值的 SwiftUI 等价）
        .animation(.easeInOut(duration: 0.07), value: frame) // fade≈70ms（短双重曝光防 mush）
        .onAppear {
            withAnimation(.easeInOut(duration: 3.2).repeatForever(autoreverses: true)) {
                breathe = true
            }
        }
    }

    @ViewBuilder
    private func portrait(_ name: String) -> some View {
        if let img = PortraitPack.shared.image(name) {
            Image(uiImage: img)
                .resizable()
                .scaledToFill()
        } else {
            // 资产缺失兜底：柔和的占位剪影（头像永不死）
            ZStack {
                Circle().fill(PP.accentSoft)
                Image(systemName: "person.crop.circle.fill")
                    .resizable()
                    .scaledToFit()
                    .padding(size * 0.22)
                    .foregroundColor(PP.accent.opacity(0.7))
            }
        }
    }

    /// canonical → A7 本地帧（0-6）；未知 id 保持闭合 0（容错）
    static func remap(_ canonical: String) -> Int {
        switch canonical {
        case "kf01", "kf07", "kf08": return 0   // 闭合
        case "kf02", "kf13", "kf15": return 1   // 微开
        case "kf09", "kf10", "kf12": return 2   // 半开档
        case "kf03", "kf14": return 3           // 中开
        case "kf04", "kf11": return 4           // 大开
        case "kf05": return 5                   // 圆孔
        case "kf06": return 6                   // 扁缝
        default: return 0
        }
    }
}

// MARK: - 资源装载（bundle PortraitPack 目录 → UIImage 缓存）
//
// v3.5 修复（头像不显示 bug 根因）：Xcode 16 文件系统同步组会把子目录"拍平"进
// bundle 根——subdirectory:"PortraitPack" 查找返回 nil → 静默灰剪影。
// 修复 = 双路径查找：先按子目录找（folder reference 场景），再按 bundle 根找
// （同步组拍平场景），最后按 Resources/PortraitPack 路径找（Info.plist 资源清单场景）。
// 三路皆空才走灰色兜底（头像永不死，但正常工程必然命中其一）。
final class PortraitPack {
    static let shared = PortraitPack()
    private init() {}
    private var cache: [String: UIImage] = [:]

    func image(_ name: String) -> UIImage? {
        if let c = cache[name] { return c }
        guard let url = Self.locate(name) else { return nil }
        guard let img = UIImage(contentsOfFile: url.path) else { return nil }
        cache[name] = img
        return img
    }

    static func locate(_ name: String) -> URL? {
        // 1) folder reference（子目录保留）
        if let u = Bundle.main.url(forResource: name, withExtension: "jpg", subdirectory: "PortraitPack") {
            return u
        }
        // 2) 同步组拍平（bundle 根）——Xcode 16 默认工程形态
        if let u = Bundle.main.url(forResource: name, withExtension: "jpg") {
            return u
        }
        // 3) 显式资源路径
        let p = Bundle.main.bundleURL.appendingPathComponent("Resources/PortraitPack/\(name).jpg")
        if FileManager.default.fileExists(atPath: p.path) {
            return p
        }
        return nil
    }

    /// 预热（进面试间前把底图+7 帧一次载入——首屏 2 秒出形象的验收线）
    func warmup() {
        image("mei")
        for f in 0...6 { image("mei_f\(f)") }
    }
}
