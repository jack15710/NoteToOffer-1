// HomeTodayCard.swift — r66 final5 Today：分区标题在卡外，卡内只有三行任务（完成态 + 任务名）。
//
// 结构：HStack [Today 16 semibold · 0/3 done 11]  →  一张 rows card（3 × 27pt，约 82pt 高）。
// 视觉行高 27pt；按钮 contentShape 向外扩 8.5pt，命中区域约 44pt。
// 首页不显示任何剩余次数；额度提示在对应流程首屏。
import SwiftUI

struct HomeTodayTask: Identifiable {
    enum Kind: Int, CaseIterable {
        case brag = 1
        case direction = 2
        case interview = 3
    }

    let kind: Kind
    let title: String
    let done: Bool

    var id: Int { kind.rawValue }
}

struct HomeTodayCard: View {
    let tasks: [HomeTodayTask]
    var onTap: (HomeTodayTask.Kind) -> Void

    private var doneCount: Int { tasks.filter(\.done).count }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            // 卡内 header（final6）：Today 15 medium textMid，0/3 done 保留。
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(L10n("Today"))
                    .font(PP.font(HomeType.sectionTitle, .medium))
                    .foregroundColor(PP.textMid)
                Spacer(minLength: 6)
                Text(L10n("{0}/3 done", doneCount))
                    .font(PP.font(HomeType.meta, .semibold))
                    .foregroundColor(doneCount == 3 ? PP.green : PP.textLow)
                    .lineLimit(1)
            }
            .padding(.horizontal, 12)
            .padding(.top, 6)
            .padding(.bottom, 2)

            VStack(spacing: 0) {
                ForEach(Array(tasks.enumerated()), id: \.element.id) { index, task in
                    if index > 0 {
                        Rectangle()
                            .fill(PP.hairline)
                            .frame(height: 0.5)
                            .padding(.leading, 26)
                    }
                    Button {
                        onTap(task.kind)
                    } label: {
                        row(task)
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("home.today.\(index + 1)")
                    .accessibilityLabel(Text(task.done ? L10n("{0} · Done", task.title) : task.title))
                }
            }
        }
        .padding(.bottom, 2)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)))
        .overlay(
            RoundedRectangle(cornerRadius: PP.radiusCard, style: .continuous)
                .strokeBorder(PP.hairline, lineWidth: 1)
        )
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("home.today.card")
    }

    private func row(_ task: HomeTodayTask) -> some View {
        HStack(spacing: 8) {
            checkCircle(task.done)
            Text(task.title)
                .font(PP.font(HomeType.body, .regular))
                .foregroundColor(task.done ? PP.textMid : PP.textHi)
                .lineLimit(1)
                .minimumScaleFactor(0.85)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 12)
        .frame(height: 26)
        // 视觉 26pt，命中区域向外扩到约 44pt（contentShape 不改变布局高度）。
        .contentShape(Rectangle().inset(by: -9))
    }

    private func checkCircle(_ done: Bool) -> some View {
        ZStack {
            Circle()
                .fill(done ? PP.green.opacity(0.16) : Color.clear)
            Circle()
                .strokeBorder(done ? PP.green : PP.textLow.opacity(0.35), lineWidth: 1.2)
            if done {
                Image(systemName: "checkmark")
                    .font(.system(size: 8, weight: .bold))
                    .foregroundColor(PP.green)
            }
        }
        .frame(width: 17, height: 17)
        .accessibilityHidden(true)
    }
}

// MARK: - 本机当日标记（只有「方向」需要；brag/面试用服务端真实记录）

enum HomeDailyChecklist {
    private static let directionKey = "pp.home.daily.direction"

    private static let dayFormatter: DateFormatter = {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "yyyy-MM-dd"
        return f
    }()

    private static var todayKey: String {
        dayFormatter.string(from: Date())
    }

    static var directionDoneToday: Bool {
        UserDefaults.standard.string(forKey: directionKey) == todayKey
    }

    static func markDirectionDone() {
        UserDefaults.standard.set(todayKey, forKey: directionKey)
    }
}
