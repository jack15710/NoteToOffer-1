// StudentVerifyView.swift — 学生身份验证（学校邮箱验证码）。
//
// 分级：0 未验证（Free 全可用，但不享学生价、不进学校聚合）/ 1 学校邮箱已验证。
import SwiftUI

struct StudentVerifyView: View {
    @EnvironmentObject var app: AppState
    @StateObject private var student = StudentAPI.shared

    @State private var status: StudentVerificationStatus?
    @State private var email = ""
    @State private var code = ""
    @State private var sending = false
    @State private var confirming = false
    @State private var message: String?
    @State private var errorText: String?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                StudentCard(title: "学生身份", kicker: "VERIFY") {
                    VStack(alignment: .leading, spacing: 8) {
                        Text(statusText).font(PP.font(15, .semibold)).foregroundColor(PP.textHi)
                        Text(status?.note ?? "用学校邮箱（.edu / .edu.cn 或指定学校域名）验证；公共邮箱不支持。")
                            .font(PP.font(11.5)).foregroundColor(PP.textMid)
                            .fixedSize(horizontal: false, vertical: true)
                        if let e = status?.verifiedEmail, !e.isEmpty {
                            Text("已验证：\(e)").font(PP.font(11)).foregroundColor(PP.green)
                        }
                    }
                }
                if (status?.level ?? 0) < 1 {
                    StudentCard(title: "验证学校邮箱", kicker: "STEP 1") {
                        VStack(alignment: .leading, spacing: 9) {
                            TextField("you@school.edu", text: $email)
                                .keyboardType(.emailAddress)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                                .padding(10)
                                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                            Button { Task { await send() } } label: {
                                StudentSecondaryButton(title: sending ? "发送中…" : "发送验证码", icon: "envelope", busy: sending)
                            }
                            .buttonStyle(.plain)
                            .disabled(sending || email.isEmpty)
                            TextField("6 位验证码", text: $code)
                                .keyboardType(.numberPad)
                                .padding(10)
                                .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous)))
                            Button { Task { await confirm() } } label: {
                                StudentSecondaryButton(title: confirming ? "验证中…" : "确认验证", icon: "checkmark.seal", busy: confirming)
                            }
                            .buttonStyle(.plain)
                            .disabled(confirming || code.isEmpty)
                            if let message { StudentInlineNote(text: message, icon: "info.circle") }
                            if let errorText { StudentInlineError(text: errorText) }
                        }
                    }
                    StudentInlineNote(text: "未验证也可以用全部 Free 功能；验证后才能享学生价、并进入学校 cohort 聚合（学校仍看不到你的随记原文）。")
                } else {
                    StudentInlineNote(text: "已验证：可享学生价并进入学校聚合。换学校邮箱可重新验证（会覆盖旧记录）。", icon: "checkmark.seal")
                }
            }
            .padding(16)
        }
        .background(PP.bg.ignoresSafeArea())
        .ppKeyboardHandling()
        .navigationTitle("学生身份验证")
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .studentToast($message)
    }

    private var statusText: String {
        switch status?.level ?? 0 {
        case 1: return "已验证（学校邮箱）"
        case 2: return "已人工复核"
        default: return "未验证"
        }
    }

    private func load() async {
        let ver = await student.verification()
        if case .ok(let s) = ver { status = s }
    }

    private func send() async {
        sending = true
        errorText = nil
        defer { sending = false }
        switch await student.startVerification(email: email.trimmingCharacters(in: .whitespaces)) {
        case .ok(let box):
            message = box.note
            if !box.debugCode.isEmpty { code = box.debugCode }
        case .fail(let e):
            errorText = e.message
        }
    }

    private func confirm() async {
        confirming = true
        errorText = nil
        defer { confirming = false }
        switch await student.confirmVerification(email: email.trimmingCharacters(in: .whitespaces), code: code) {
        case .ok(let s):
            status = s
            message = "验证成功"
            // TODO(r126): 学生邮箱验证通过后的权益发放 hook 接在这里
            //（服务端 grant 是后续任务；本 pass 只保留验证入口，不实现发放）。
            await app.loadStudentProfile()
        case .fail(let e):
            errorText = e.message
        }
    }
}
