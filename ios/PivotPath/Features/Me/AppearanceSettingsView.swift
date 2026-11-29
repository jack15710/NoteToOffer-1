// AppearanceSettingsView.swift — 我的 → Appearance（v7.1 r32）
// Light 默认；Dark 暖炭灰；System 跟随系统。选择持久化，根部 preferredColorScheme 即时生效。
import SwiftUI

struct AppearanceSettingsView: View {
    @ObservedObject private var theme = ThemeManager.shared

    var body: some View {
        List {
            Section {
                ForEach(AppAppearance.allCases) { mode in
                    Button {
                        theme.setAppearance(mode)
                    } label: {
                        HStack(spacing: 12) {
                            Image(systemName: mode.symbol)
                                .font(.system(size: 17, weight: .semibold))
                                .foregroundColor(theme.appearance == mode ? PP.accentText : PP.textMid)
                                .frame(width: 26)
                            Text(mode.displayName)
                                .font(PP.font(16, .semibold))
                                .foregroundColor(PP.textHi)
                            Spacer()
                            if theme.appearance == mode {
                                Image(systemName: "checkmark.circle.fill")
                                    .foregroundColor(PP.accentText)
                            }
                        }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("appearance-row-\(mode.rawValue)")
                    .accessibilityAddTraits(theme.appearance == mode ? .isSelected : [])
                    .accessibilityValue(theme.appearance == mode ? L10n("Selected") : L10n("Not selected"))
                }
            } header: {
                Text(L10n("Theme"))
            } footer: {
                Text(L10n("Light is the default. Dark keeps a warm charcoal palette; System follows your device setting."))
            }

            Section {
                Text(L10n("The interface updates immediately. Your account, resume reviews and interview history are unchanged."))
                    .font(PP.font(12))
                    .foregroundColor(PP.textLow)
            }
        }
        .scrollContentBackground(.hidden)
        .background(PP.bg)
        .navigationTitle(L10n("Appearance"))
    }
}
