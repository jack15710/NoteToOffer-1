// HomeIndustry.swift — r66 首页顶部细长「行业动态」条 + 行业列表 + 应用内详情。
//
// 数据：GET /api/industry/brief（公开、无需登录；HomeView 可选流量池 6s 预算）。
// 形态：v3 三条 28pt 细行（共 84pt）的行业动态卡，无数据整条隐藏；
//       点击 push 到行业列表（同一份 IndustryBrief，卡片沿用 r65 雷达卡信息层级），
//       列表项点击在应用内展开详情（服务端不下发 source_url，不跳外链）。
// 位置：品牌行下方、主卡上方——不放进 Today。
import SwiftUI

struct HomeIndustryTicker: View {
    let events: [IndustryBrief.Event]
    var onTap: () -> Void

    private var rows: [IndustryBrief.Event] { Array(events.prefix(3)) }

    var body: some View {
        Button(action: onTap) {
            VStack(spacing: 0) {
                ForEach(Array(rows.enumerated()), id: \.offset) { index, event in
                    HStack(spacing: 7) {
                        Circle()
                            .fill(PP.accent)
                            .frame(width: 6, height: 6)
                        Text(event.company)
                            .font(PP.font(HomeType.body, .semibold))
                            .foregroundColor(PP.textHi)
                            .lineLimit(1)
                            .layoutPriority(2)
                        Text("·")
                            .font(PP.font(HomeType.body))
                            .foregroundColor(PP.textLow)
                        Text(fact(event))
                            .font(PP.font(HomeType.body))
                            .foregroundColor(PP.textMid)
                            .lineLimit(1)
                            .truncationMode(.tail)
                            .layoutPriority(1)
                        Spacer(minLength: 0)
                    }
                    .padding(.horizontal, 10)
                    .frame(height: 28)
                    .overlay(alignment: .bottom) {
                        if index < rows.count - 1 {
                            Rectangle().fill(PP.hairline).frame(height: 0.5).padding(.leading, 23)
                        }
                    }
                }
            }
            .frame(maxWidth: .infinity)
            .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: PP.radiusTile, style: .continuous)))
            .overlay(
                RoundedRectangle(cornerRadius: PP.radiusTile, style: .continuous)
                    .strokeBorder(PP.hairline, lineWidth: 1)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("home.industry.ticker")
        .accessibilityLabel(Text(L10n("Industry news")))
    }

    private func fact(_ event: IndustryBrief.Event) -> String {
        let label = event.number_label?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if !label.isEmpty { return label }
        let summary = (event.summary ?? event.note ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !summary.isEmpty { return summary }
        return event.kind == "layoff" ? L10n("Cutting back") : L10n("Hiring")
    }
}

// MARK: - 行业列表（ticker 点击进入）

struct HomeIndustryFeedView: View {
    let events: [IndustryBrief.Event]
    let updatedAt: String?

    @State private var selected: IndustrySelection?

    var body: some View {
        ScrollView {
            LazyVStack(spacing: 12) {
                ForEach(Array(events.enumerated()), id: \.offset) { index, event in
                    Button {
                        selected = IndustrySelection(index: index, event: event)
                    } label: {
                        row(event)
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("home.industry.row.\(index + 1)")
                }
                Text(L10n("In-app summary · No external link"))
                    .font(PP.font(HomeType.caption))
                    .foregroundColor(PP.textLow)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.top, 4)
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle(L10n("Industry news"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                if let updatedAt, !updatedAt.isEmpty {
                    Text(L10n("Updated {0}", L10nFormat.shortDate(updatedAt)))
                        .font(PP.font(HomeType.caption))
                        .foregroundColor(PP.textLow)
                }
            }
        }
        .sheet(item: $selected) { selection in
            HomeIndustryDetailSheet(event: selection.event)
                .presentationDetents([.medium, .large])
                .presentationDragIndicator(.visible)
        }
    }

    private func row(_ event: IndustryBrief.Event) -> some View {
        VStack(alignment: .leading, spacing: 7) {
            HStack(spacing: 6) {
                kindBadge(event.kind)
                Spacer(minLength: 6)
                if let label = event.number_label, !label.isEmpty {
                    Text(label)
                        .font(PP.font(HomeType.meta, .bold))
                        .foregroundColor(kindColor(event.kind))
                        .lineLimit(1)
                        .minimumScaleFactor(0.8)
                }
                Image(systemName: "chevron.right")
                    .font(.system(size: 11, weight: .semibold))
                    .foregroundColor(PP.textLow)
            }
            Text(event.company)
                .font(PP.font(17, .bold))
                .foregroundColor(PP.textHi)
                .lineLimit(1)
            Text(event.summary ?? event.note ?? "")
                .font(PP.font(HomeType.body))
                .foregroundColor(PP.textMid)
                .lineLimit(2)
                .fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 5) {
                if let src = event.source_name, !src.isEmpty {
                    Text(L10n("Source: {0}", src)).lineLimit(1)
                }
                if let at = event.at, !at.isEmpty {
                    Text("·")
                    Text(L10nFormat.shortDate(at)).lineLimit(1)
                }
                Spacer(minLength: 0)
                if let direction = event.direction, !direction.isEmpty {
                    Text(direction)
                        .lineLimit(1)
                        .minimumScaleFactor(0.8)
                }
            }
            .font(PP.font(HomeType.meta))
            .foregroundColor(PP.textLow)
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)))
        .overlay(
            RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)
                .strokeBorder(kindColor(event.kind).opacity(0.16), lineWidth: 1)
        )
    }

    private func kindBadge(_ kind: String) -> some View {
        let color = kindColor(kind)
        return Text(kind == "layoff" ? L10n("Cutting back") : L10n("Hiring"))
            .font(PP.font(HomeType.caption, .bold))
            .foregroundColor(color)
            .padding(.horizontal, 7)
            .padding(.vertical, 2.5)
            .background(color.opacity(0.13).clipShape(Capsule()))
    }

    private func kindColor(_ kind: String) -> Color {
        kind == "layoff" ? PP.red : PP.green
    }
}

private struct IndustrySelection: Identifiable {
    let index: Int
    let event: IndustryBrief.Event
    var id: Int { index }
}

// MARK: - 应用内详情（不跳外链）

struct HomeIndustryDetailSheet: View {
    let event: IndustryBrief.Event
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    HStack(spacing: 6) {
                        Text(event.kind == "layoff" ? L10n("Cutting back") : L10n("Hiring"))
                            .font(PP.font(HomeType.caption, .bold))
                            .foregroundColor(tint)
                            .padding(.horizontal, 7).padding(.vertical, 3)
                            .background(tint.opacity(0.13).clipShape(Capsule()))
                        if let label = event.number_label, !label.isEmpty {
                            Text(label)
                                .font(PP.font(HomeType.meta, .bold))
                                .foregroundColor(tint)
                        }
                        Spacer(minLength: 0)
                        if let at = event.at, !at.isEmpty {
                            Text(L10nFormat.shortDate(at))
                                .font(PP.font(HomeType.caption))
                                .foregroundColor(PP.textLow)
                        }
                    }

                    Text(event.company)
                        .font(PP.font(HomeType.sectionTitle, .bold))
                        .foregroundColor(PP.textHi)
                        .fixedSize(horizontal: false, vertical: true)

                    if let direction = event.direction, !direction.isEmpty {
                        Text(direction)
                            .font(PP.font(HomeType.meta, .semibold))
                            .foregroundColor(PP.textMid)
                            .padding(.horizontal, 9).padding(.vertical, 4)
                            .background(PP.bgCardHi.clipShape(Capsule()))
                    }

                    if let summary = event.summary ?? event.note, !summary.isEmpty {
                        Text(summary)
                            .font(PP.font(HomeType.body))
                            .foregroundColor(PP.textHi)
                            .fixedSize(horizontal: false, vertical: true)
                    }

                    if let note = event.note, let summary = event.summary, note != summary, !note.isEmpty {
                        Text(note)
                            .font(PP.font(HomeType.meta))
                            .foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                    }

                    if let hint = event.action_hint, !hint.isEmpty {
                        HStack(alignment: .top, spacing: 8) {
                            Image(systemName: "arrow.right.circle.fill")
                                .font(.system(size: 14, weight: .semibold))
                                .foregroundColor(PP.accentText)
                                .padding(.top, 1)
                            Text(hint)
                                .font(PP.font(HomeType.meta, .medium))
                                .foregroundColor(PP.textMid)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                        .padding(12)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(PP.accent.opacity(colorScheme == .dark ? 0.10 : 0.07)
                            .clipShape(RoundedRectangle(cornerRadius: PP.radiusTile, style: .continuous)))
                    }

                    if let src = event.source_name, !src.isEmpty {
                        HStack(spacing: 5) {
                            Image(systemName: "checkmark.seal")
                                .font(.system(size: 11))
                            Text(L10n("Source: {0}", src))
                        }
                        .font(PP.font(HomeType.caption))
                        .foregroundColor(PP.textLow)
                    }

                    Text(L10n("In-app summary · No external link"))
                        .font(PP.font(HomeType.caption))
                        .foregroundColor(PP.textLow)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .padding(20)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(L10n("Industry news"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(L10n("Close")) { dismiss() }
                        .font(PP.font(HomeType.meta, .semibold))
                        .foregroundColor(PP.accentText)
                }
            }
        }
    }

    private var tint: Color {
        event.kind == "layoff" ? PP.red : PP.green
    }
}
