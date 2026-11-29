// JDDecodeView.swift — JD 解码屏（index-4 屏 4）：三层解码 + 押题清单（含划掉考点）。
import SwiftUI

struct JDDecodeView: View {
    let dig: DigReport
    @State private var layer = "real"

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                layerSwitch
                layerContent
                if let preds = dig.prediction_list, !preds.isEmpty {
                    predictionList(preds)
                }
                if let mc = dig.market_calibration {
                    marketCard(mc)
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("JD demand decode"))
        .navigationBarTitleDisplayMode(.inline)
    }

    private var layerSwitch: some View {
        HStack(spacing: 8) {
            layerBtn("surface", L10n("Literal"))
            layerBtn("real", L10n("Write X to Y"))
            layerBtn("latent", L10n("Blind spot"))
        }
        .modifier(PP.cardBG())
    }

    private func layerBtn(_ key: String, _ label: String) -> some View {
        Button {
            layer = key
        } label: {
            Text(label)
                .font(PP.font(13, .semibold))
                .foregroundColor(layer == key ? PP.onAccent : PP.textMid)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 8)
                .background(layer == key ? PP.accent : .clear)
                .clipShape(Capsule())
        }
        .buttonStyle(.plain)
    }

    @ViewBuilder
    private var layerContent: some View {
        if let jd = dig.jd_decode {
            switch layer {
            case "surface":
                listCard(jd.surface ?? [], icon: "text.quote", tint: PP.textMid)
            case "real":
                realList(jd.real ?? [])
            default:
                listCard(jd.latent ?? [], icon: "eye.trianglebadge.exclamationmark", tint: PP.yellow)
            }
        }
    }

    private func realList(_ items: [DigReport.JDDecode.RealItem]) -> some View {
        VStack(spacing: 10) {
            ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                VStack(alignment: .leading, spacing: 6) {
                    HStack(spacing: 6) {
                        Image(systemName: "arrow.triangle.swap").font(.system(size: 11)).foregroundColor(PP.accentText)
                        Text(item.jd_says).font(PP.font(13)).foregroundColor(PP.textLow).strikethrough()
                    }
                    Text(L10n("Actual requirements: {0}", item.actually_wants))
                        .font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                    Text(item.why).font(PP.font(11)).foregroundColor(PP.textMid)
                }
                .modifier(PP.cardBG())
            }
        }
    }

    private func listCard(_ items: [String], icon: String, tint: Color) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            ForEach(items, id: \.self) { s in
                Label(s, systemImage: icon).font(PP.font(13)).foregroundColor(PP.textHi)
            }
        }
        .modifier(PP.cardBG())
    }

    private func predictionList(_ preds: [DigReport.Prediction]) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("List of topics")).font(PP.font(17, .bold)).foregroundColor(PP.textHi)
            ForEach(preds) { p in
                HStack(spacing: 10) {
                    PPBadge(text: p.probability == "high" ? L10n("High probability") : p.probability == "mid" ? L10n("Possible") : L10n("Small probability"),
                            tint: p.probability == "high" ? PP.red : p.probability == "mid" ? PP.yellow : PP.textLow)
                    Text(p.question)
                        .font(PP.font(13))
                        .foregroundColor(p.struck ? PP.textLow : PP.textHi)
                        .strikethrough(p.struck)
                    Spacer()
                }
                .padding(10)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
            }
            Text(L10n("Crossed out = already covered by your quiz/sparring practice, don’t waste any more time"))
                .font(PP.font(11)).foregroundColor(PP.textLow)
        }
        .modifier(PP.cardBG())
    }

    private func marketCard(_ mc: DigReport.MarketCalibration) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Market Calibration · vs {0} Top 25%", mc.pool)).font(PP.font(17, .bold)).foregroundColor(PP.textHi)
            ForEach(Array((mc.vs_pool ?? []).enumerated()), id: \.offset) { _, vs in
                HStack {
                    Text(vs.dim).font(PP.font(13)).foregroundColor(PP.textMid)
                    Spacer()
                    Text(L10n("You {0} · Top25 {1}", vs.you, vs.pool_top25))
                        .font(PP.font(12)).foregroundColor(PP.textHi)
                }
                .padding(10)
                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10)))
            }
        }
        .modifier(PP.cardBG())
    }
}
