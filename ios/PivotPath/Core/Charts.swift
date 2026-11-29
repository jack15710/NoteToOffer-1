// Charts.swift — v3.8 资产可视化组件：五维雷达图 / 五维能力条 / 证据卡 / 可达分对账条。
// 纯 SwiftUI Shape 绘制（iOS 16+，无第三方依赖）；全部组件对旧报告（nil 资产）有降级态。
// v3.11.0 PRD v1.5 FR-A：钱途档位梯子 SalaryLadderView 全线下线（唯一消费方 AssetVaultView 槽位②已改为方向薪资对比）。
import SwiftUI

// MARK: - 五维雷达图

/// 五边形雷达图：网格 4 层 + 数据多边形 + 维度标签。
/// 顶点从正上方开始顺时针排列，与 dimKeys 顺序一致。
struct RadarChartView: View {
    let scores: DimensionScores
    var tint: Color = PP.accent

    private var values: [Double] {
        DimensionScores.dimKeys.map { scores.value(forKey: $0.key) }
    }

    var body: some View {
        VStack(spacing: 6) {
            ZStack {
                // 网格层（4 圈）
                ForEach(1...4, id: \.self) { ring in
                    RadarPolygonShape(fractions: Array(repeating: Double(ring) / 4.0, count: 5))
                        .stroke(PP.textLow.opacity(0.35), lineWidth: 1)
                }
                // 轴线
                ForEach(0..<5, id: \.self) { i in
                    RadarPolygonShape(fractions: fractionsOnly(axis: i))
                        .stroke(PP.textLow.opacity(0.25), lineWidth: 1)
                }
                // 数据多边形
                RadarPolygonShape(fractions: values.map { min(max($0 / 100, 0), 1) })
                    .fill(tint.opacity(0.30))
                RadarPolygonShape(fractions: values.map { min(max($0 / 100, 0), 1) })
                    .stroke(tint, lineWidth: 2)
                // 数据点
                ForEach(Array(values.enumerated()), id: \.offset) { i, v in
                    Circle()
                        .fill(tint)
                        .frame(width: 7, height: 7)
                        .position(RadarGeometry.point(index: i, fraction: min(max(v / 100, 0), 1), side: 190))
                }
            }
            .frame(width: 190, height: 190)

            // 中心均分（五维平均）
            // v3.13.0 FR-A：五维均分平滑镜像 n=5
            Text(L10n("Five-dimensional equal division {0}", InteractMath.smoothInt(scores.average, n: 5)))
                .font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
        }
    }

    /// 只有第 i 轴为 1、其余为 0 的退化多边形 = 轴线
    private func fractionsOnly(axis: Int) -> [Double] {
        (0..<5).map { $0 == axis ? 1 : 0 }
    }
}

/// 雷达图几何：正五边形顶点坐标（顶点 0 在正上方，顺时针）
enum RadarGeometry {
    static func angle(index: Int) -> Double {
        (Double(index) / 5.0) * 2 * .pi - .pi / 2
    }
    static func point(index: Int, fraction: Double, side: CGFloat) -> CGPoint {
        let r = Double(side) / 2.0
        let a = angle(index: index)
        return CGPoint(x: r + cos(a) * r * fraction,
                       y: r + sin(a) * r * fraction)
    }
}

/// 闭五边形（fraction 0-1 每轴；支持退化轴线画法）
struct RadarPolygonShape: Shape {
    let fractions: [Double]
    func path(in rect: CGRect) -> Path {
        var p = Path()
        let side = min(rect.width, rect.height)
        let n = fractions.count
        guard n >= 3 else { return p }
        for i in 0..<n {
            let pt = RadarGeometry.point(index: i, fraction: fractions[i], side: side)
            if i == 0 { p.move(to: pt) } else { p.addLine(to: pt) }
        }
        p.closeSubpath()
        return p
    }
}

// MARK: - 五维能力条（雷达图的列表形态；带口径提示）

struct DimBarList: View {
    let scores: DimensionScores
    var tint: Color = PP.accent

    var body: some View {
        VStack(spacing: 10) {
            ForEach(DimensionScores.dimKeys, id: \.key) { dim in
                HStack(spacing: 10) {
                    Text(dim.label)
                        .font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
                        .frame(width: 74, alignment: .leading)
                    GeometryReader { g in
                        ZStack(alignment: .leading) {
                            Capsule().fill(PP.bgCardHi)
                            Capsule()
                                .fill(tint.opacity(0.85))
                                .frame(width: max(4, g.size.width * min(max(scores.value(forKey: dim.key) / 100, 0), 1)))
                        }
                    }
                    .frame(height: 8)
                    Text("\(Int(scores.value(forKey: dim.key)))")
                        .font(PP.font(12, .bold)).foregroundColor(PP.textHi)
                        .frame(width: 30, alignment: .trailing)
                }
            }
        }
    }
}

// MARK: - 证据卡（quote 逐字原文 + 出处 + 支撑维度 + 服务端核验徽标）

struct EvidenceCard: View {
    let evidence: DirectionEvidence

    var body: some View {
        VStack(alignment: .leading, spacing: 7) {
            HStack(spacing: 6) {
                Image(systemName: "text.quote")
                    .font(PP.font(11, .bold)).foregroundColor(PP.accentText)
                Text(L10nPunct.quoted(evidence.quote))
                    .font(PP.font(13, .medium)).foregroundColor(PP.textHi)
                    .lineLimit(4)
            }
            HStack(spacing: 8) {
                PPBadge(text: evidence.source, tint: PP.blue)
                PPBadge(text: L10n("Support: {0}", evidence.supportsLabel), tint: PP.accentText)
                Spacer(minLength: 0)
                Label(L10n("Verbatim verification"), systemImage: "checkmark.seal.fill")
                    .font(PP.font(10, .bold)).foregroundColor(PP.green)
            }
        }
        .padding(11)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
    }
}

// MARK: - 可达分对账条（当前能力分 → 补齐后可达区间）

struct ScoreRangeBar: View {
    let current: Double          // 当前能力分
    let range: [Double]          // [下限, 上限]

    private var lo: Double { range.first ?? current }
    private var hi: Double { range.count > 1 ? range[1] : (range.first ?? current) }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(L10n("Reconciliation commitment · Achievable after filling the gap"))
                    .font(PP.font(11, .semibold)).foregroundColor(PP.textMid)
                Spacer()
                Text(L10n("{0}-{1} points", Int(lo), Int(hi)))
                    .font(PP.font(15, .bold)).foregroundColor(PP.green)
            }
            // 标尺：0-100，标当前点与可达区间带
            GeometryReader { g in
                let w = g.size.width
                ZStack(alignment: .leading) {
                    Capsule().fill(PP.bgCardHi)
                    Capsule() // 可达区间带
                        .fill(PP.green.opacity(0.35))
                        .frame(width: max(6, w * CGFloat((hi - lo) / 100)))
                        .offset(x: w * CGFloat(lo / 100))
                    Circle() // 当前分指针
                        .fill(PP.accent)
                        .frame(width: 10, height: 10)
                        .offset(x: w * CGFloat(min(max(current / 100, 0), 1)) - 5)
                }
            }
            .frame(height: 10)
            HStack {
                Text(L10n("Now {0}", Int(current)))
                    .font(PP.font(11, .bold)).foregroundColor(PP.accentText)
                Spacer()
                Text(L10n("Rule: stay conservative. Promises you can't back up destroy credibility."))
                    .font(PP.font(9)).foregroundColor(PP.textLow)
            }
        }
        .padding(11)
        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 12)))
    }
}
