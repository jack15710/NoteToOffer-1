// LanguageSettingsView.swift — 我的 → Language（v7.1 r31）
// 默认 English；中文是可选第二语言包；选择持久化；新增语言只需在 AppLanguage 注册。
import SwiftUI

struct LanguageSettingsView: View {
    @ObservedObject private var loc = LocalizationManager.shared

    var body: some View {
        List {
            Section {
                Picker(L10n("App language"), selection: Binding(
                    get: { loc.language },
                    set: { loc.setLanguage($0) })) {
                    ForEach(LocalizationManager.supported) { lang in
                        Text(lang.displayName).tag(lang)
                    }
                }
                .pickerStyle(.menu)
                .accessibilityIdentifier("app-language-picker")
            } header: {
                Text(L10n("App language"))
            } footer: {
                Text(L10n("Interface language only. Resume reports and final resumes follow the resume language you choose in the review flow. More languages coming."))
            }

            Section {
                Text(L10n("The app defaults to English. Your choice is saved on this device."))
                    .font(PP.font(12))
                    .foregroundColor(PP.textLow)
                Text(L10n("Switching language updates the interface immediately. Your account, resume reviews and interview history are unchanged."))
                    .font(PP.font(12))
                    .foregroundColor(PP.textLow)
            }
        }
        .scrollContentBackground(.hidden)
        .background(PP.bg)
        .navigationTitle(L10n("Language"))
    }
}
