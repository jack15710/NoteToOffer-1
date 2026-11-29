// AccountUpgradeSheet.swift — 注册 / 绑定邮箱多步 sheet（设备匿名账号走 bind；无账号走 register）。
//
// 接口（后端进行中，按契约）：
//   POST /api/auth/email/send-code {email,purpose}
//   POST /api/auth/register {email,code,username,password,device}
//   POST /api/auth/bind {email,code,username,password}   (token)
//   GET  /api/auth/check-username?u=
import SwiftUI

enum AccountUpgradeMode: String {
    case register
    case bind

    var purpose: String { rawValue }
    var title: String { L10n("Register or link email") }
    var submitTitle: String {
        self == .bind ? L10n("Link email & upgrade") : L10n("Create account")
    }
}

struct AccountUpgradeSheet: View {
    let mode: AccountUpgradeMode
    var prefillEmail: String = ""
    var onSuccess: (() -> Void)? = nil

    @Environment(\.dismiss) private var dismiss
    @EnvironmentObject var app: AppState

    @State private var step = 1
    @State private var email = ""
    @State private var code = ""
    @State private var codeSent = false
    @State private var codeCooldown = 0
    @State private var codeDeliveryLog = false
    @State private var codeTask: Task<Void, Never>?
    @State private var sendingCode = false

    @State private var username = ""
    @State private var usernameState: UsernameState = .idle
    @State private var usernameTask: Task<Void, Never>?

    @State private var password = ""
    @State private var confirmPassword = ""
    @State private var busy = false
    @State private var errorMessage: String?
    @State private var errorCode: String?

    @State private var successEmail = ""
    @State private var successUsername = ""

    private enum UsernameState: Equatable {
        case idle
        case checking
        case available
        case taken(String)
        case unavailable
    }

    private var emailValid: Bool {
        let e = email.trimmingCharacters(in: .whitespacesAndNewlines)
        return e.contains("@") && e.contains(".") && e.count >= 6
    }

    private var codeValid: Bool {
        code.count == 6 && code.allSatisfy(\.isNumber)
    }

    private var usernameValid: Bool {
        username.trimmingCharacters(in: .whitespacesAndNewlines).count >= 3
    }

    private var passwordRules: (length: Bool, upper: Bool, lower: Bool, digit: Bool) {
        (password.count >= 8,
         password.range(of: "[A-Z]", options: .regularExpression) != nil,
         password.range(of: "[a-z]", options: .regularExpression) != nil,
         password.range(of: "[0-9]", options: .regularExpression) != nil)
    }

    private var passwordValid: Bool {
        let r = passwordRules
        return r.length && r.upper && r.lower && r.digit
    }

    private var confirmValid: Bool { !confirmPassword.isEmpty && confirmPassword == password }

    private var canSubmit: Bool {
        let usernameOK: Bool = {
            switch usernameState {
            case .available, .unavailable, .idle: return true
            case .checking, .taken: return false
            }
        }()
        return emailValid && codeValid && usernameValid && usernameOK && passwordValid && confirmValid && !busy
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    header
                    if let errorMessage {
                        errorBanner(errorMessage)
                    }
                    switch step {
                    case 1: emailStep
                    case 2: profileStep
                    default: successStep
                    }
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            .navigationTitle(mode.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(L10n("Close")) { dismiss() }
                }
            }
            .ppKeyboardDone()
            .onAppear {
                if email.isEmpty { email = prefillEmail }
                applyQAIfNeeded()
            }
            .onDisappear {
                codeTask?.cancel()
                usernameTask?.cancel()
            }
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(L10n("Step {0} of 3", step))
                .font(PP.font(11, .semibold)).foregroundColor(PP.textLow)
            Text(stepTitle)
                .font(PP.font(22, .bold)).foregroundColor(PP.textHi)
            if step < 3 {
                Text(stepSubtitle)
                    .font(PP.font(12)).foregroundColor(PP.textMid)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityIdentifier("auth.step.\(step)")
    }

    private var stepTitle: String {
        switch step {
        case 1: return L10n("Verify your email")
        case 2: return L10n("Choose a username and password")
        default: return L10n("You're all set")
        }
    }

    private var stepSubtitle: String {
        if step == 1 {
            return mode == .bind
                ? L10n("Link an email to this device account. Your reviews, interviews and entitlements stay exactly where they are.")
                : L10n("Create a formal account with your email. You can sign in on a new phone with it later.")
        }
        return L10n("Your username is public; your password must be at least 8 characters with uppercase, lowercase and a number.")
    }

    // MARK: - Step 1

    private var emailStep: some View {
        VStack(alignment: .leading, spacing: 14) {
            VStack(alignment: .leading, spacing: 6) {
                fieldLabel(L10n("Email"))
                TextField(L10n("you@example.com"), text: $email)
                    .keyboardType(.emailAddress)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .textFieldStyle(PPFieldStyle())
                    .accessibilityIdentifier("auth.email")
                    .onChange(of: email) { _, _ in errorMessage = nil }
            }

            HStack(spacing: 10) {
                Button { Task { await sendCode() } } label: {
                    HStack(spacing: 6) {
                        if sendingCode { ProgressView().controlSize(.small).tint(PP.accentText) }
                        Text(codeCooldown > 0
                             ? L10n("Resend in {0}s", codeCooldown)
                             : (codeSent ? L10n("Resend code") : L10n("Send code")))
                            .font(PP.font(13, .semibold))
                    }
                    .foregroundColor(canSendCode ? PP.accentText : PP.textLow)
                    .frame(maxWidth: .infinity, minHeight: 46)
                    .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 11)))
                }
                .buttonStyle(.plain)
                .disabled(!canSendCode || sendingCode)
                .accessibilityIdentifier("auth.sendcode")
            }

            VStack(alignment: .leading, spacing: 6) {
                fieldLabel(L10n("6-digit code"))
                TextField(L10n("Enter the 6-digit code"), text: $code)
                    .keyboardType(.numberPad)
                    .textContentType(.oneTimeCode)
                    .textFieldStyle(PPFieldStyle())
                    .accessibilityIdentifier("auth.code")
                    .onChange(of: code) { _, v in
                        let digits = v.filter(\.isNumber)
                        if digits != v { code = String(digits.prefix(6)) }
                        if code.count > 6 { code = String(code.prefix(6)) }
                        errorMessage = nil
                    }
                if codeDeliveryLog {
                    Text(L10n("Email delivery isn't configured on this server — the code is printed in the server log."))
                        .font(PP.font(10)).foregroundColor(PP.textLow)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }

            Button {
                guard emailValid, codeValid else { return }
                errorMessage = nil
                step = 2
            } label: {
                PPPrimaryButton(title: L10n("Verify code"), height: 48)
            }
            .buttonStyle(.plain)
            .disabled(!emailValid || !codeValid)
            .accessibilityIdentifier("auth.verify")
        }
    }

    private var canSendCode: Bool {
        emailValid && codeCooldown == 0
    }

    // MARK: - Step 2

    private var profileStep: some View {
        VStack(alignment: .leading, spacing: 14) {
            VStack(alignment: .leading, spacing: 6) {
                fieldLabel(L10n("Username"))
                TextField(L10n("3+ characters"), text: $username)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .textFieldStyle(PPFieldStyle())
                    .accessibilityIdentifier("auth.username")
                    .onChange(of: username) { _, _ in scheduleUsernameCheck() }
                usernameStatus
            }

            VStack(alignment: .leading, spacing: 6) {
                fieldLabel(L10n("Password"))
                SecureField(L10n("At least 8 characters"), text: $password)
                    .textContentType(.newPassword)
                    .textFieldStyle(PPFieldStyle())
                    .accessibilityIdentifier("auth.password")
                VStack(alignment: .leading, spacing: 3) {
                    ruleRow(L10n("At least 8 characters"), passwordRules.length)
                    ruleRow(L10n("One uppercase letter"), passwordRules.upper)
                    ruleRow(L10n("One lowercase letter"), passwordRules.lower)
                    ruleRow(L10n("One number"), passwordRules.digit)
                }
                fieldLabel(L10n("Confirm password"))
                SecureField(L10n("Confirm password"), text: $confirmPassword)
                    .textContentType(.newPassword)
                    .textFieldStyle(PPFieldStyle())
                    .accessibilityIdentifier("auth.password.confirm")
                if !confirmPassword.isEmpty && !confirmValid {
                    Text(L10n("Passwords don't match."))
                        .font(PP.font(10)).foregroundColor(PP.red)
                }
            }

            Button { step = 1; errorMessage = nil } label: {
                Text(L10n("Back"))
                    .font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
                    .frame(maxWidth: .infinity, minHeight: 36)
            }
            .buttonStyle(.plain)

            Button { Task { await submit() } } label: {
                PPPrimaryButton(title: busy ? L10n("Submitting…") : mode.submitTitle, loading: busy, height: 48)
            }
            .buttonStyle(.plain)
            .disabled(!canSubmit)
            .accessibilityIdentifier("auth.submit")
        }
    }

    @ViewBuilder private var usernameStatus: some View {
        switch usernameState {
        case .idle:
            Text(L10n("3+ characters. We'll check availability as you type."))
                .font(PP.font(10)).foregroundColor(PP.textLow)
        case .checking:
            HStack(spacing: 5) {
                ProgressView().controlSize(.mini)
                Text(L10n("Checking username…")).font(PP.font(10)).foregroundColor(PP.textMid)
            }
        case .available:
            Label(L10n("Username available"), systemImage: "checkmark.circle.fill")
                .font(PP.font(10, .semibold)).foregroundColor(PP.green)
        case .taken(let reason):
            Label(reason.isEmpty ? L10n("Username is taken") : reason, systemImage: "xmark.circle.fill")
                .font(PP.font(10, .semibold)).foregroundColor(PP.red)
                .fixedSize(horizontal: false, vertical: true)
        case .unavailable:
            Text(L10n("Couldn't check the username right now; we'll verify it when you submit."))
                .font(PP.font(10)).foregroundColor(PP.yellow)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    // MARK: - Step 3

    private var successStep: some View {
        VStack(alignment: .leading, spacing: 16) {
            HStack(spacing: 8) {
                Image(systemName: "checkmark.seal.fill")
                    .font(.system(size: 22)).foregroundColor(PP.green)
                Text(L10n("Account ready"))
                    .font(PP.font(20, .bold)).foregroundColor(PP.textHi)
            }
            VStack(alignment: .leading, spacing: 8) {
                successRow(L10n("Email"), successEmail)
                successRow(L10n("Username"), "@" + successUsername)
                HStack(spacing: 6) {
                    Text(L10n("Status")).font(PP.font(12)).foregroundColor(PP.textLow)
                    Spacer()
                    Label(L10n("Verified"), systemImage: "checkmark.circle.fill")
                        .font(PP.font(12, .semibold)).foregroundColor(PP.green)
                }
            }
            .padding(12)
            .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 12)))
            Text(mode == .bind
                 ? L10n("Your device account is now a formal account. Your reviews, interviews and entitlements are unchanged.")
                 : L10n("You can now sign in on a new phone with this email and password."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .fixedSize(horizontal: false, vertical: true)
            Button {
                onSuccess?()
                dismiss()
            } label: {
                PPPrimaryButton(title: L10n("Done"), height: 48)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("auth.done")
        }
        .accessibilityIdentifier("auth.step.3")
    }

    // MARK: - Actions

    private func sendCode() async {
        guard canSendCode else { return }
        sendingCode = true
        errorMessage = nil
        let e = email.trimmingCharacters(in: .whitespacesAndNewlines)
        let r = await APIClient.shared.sendEmailCode(email: e, purpose: mode.purpose)
        sendingCode = false
        switch r {
        case .ok(let box):
            codeSent = true
            codeDeliveryLog = box.sent == false || box.delivery == "log"
            startCooldown(seconds: 60)
        case .fail(let e):
            errorCode = e.code
            errorMessage = mapError(e)
            if e.code == "RATE_LIMITED" { startCooldown(seconds: 60) }
        }
    }

    private func startCooldown(seconds: Int) {
        codeCooldown = max(1, seconds)
        codeTask?.cancel()
        codeTask = Task { @MainActor in
            while codeCooldown > 0 && !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 1_000_000_000)
                if Task.isCancelled { return }
                codeCooldown = max(0, codeCooldown - 1)
            }
        }
    }

    private func scheduleUsernameCheck() {
        usernameTask?.cancel()
        let u = username.trimmingCharacters(in: .whitespacesAndNewlines)
        guard u.count >= 3 else { usernameState = .idle; return }
        usernameState = .checking
        usernameTask = Task { @MainActor in
            try? await Task.sleep(nanoseconds: 400_000_000)
            if Task.isCancelled { return }
            let r = await APIClient.shared.checkUsername(u)
            if Task.isCancelled { return }
            switch r {
            case .ok(let box):
                usernameState = box.available ? .available : .taken(box.reason ?? L10n("Username is taken"))
            case .fail:
                usernameState = .unavailable
            }
        }
    }

    private func submit() async {
        guard !busy else { return }
        guard canSubmit else { return }
        busy = true
        errorMessage = nil
        let e = email.trimmingCharacters(in: .whitespacesAndNewlines)
        let u = username.trimmingCharacters(in: .whitespacesAndNewlines)
        let r: APIResult<Void>
        if mode == .bind {
            r = await APIClient.shared.bindEmailCode(email: e, code: code, username: u, password: password)
        } else {
            r = await APIClient.shared.registerEmail(email: e, code: code, username: u, password: password)
        }
        busy = false
        switch r {
        case .ok:
            successEmail = e
            successUsername = u
            app.resetScopedState()
            await app.reloadAccount()
            await app.loadPaywall()
            await app.loadStudentProfile()
            step = 3
        case .fail(let e):
            errorCode = e.code
            errorMessage = mapError(e)
            switch e.code {
            case "CODE_INVALID", "CODE_EXPIRED", "EMAIL_NOT_VERIFIED":
                step = 1
                if e.code == "EMAIL_NOT_VERIFIED" {
                    errorMessage = L10n("Email not verified. Send a new code and verify to continue.")
                }
            case "EMAIL_TAKEN", "USERNAME_TAKEN":
                if e.code == "USERNAME_TAKEN" {
                    usernameState = .taken(L10n("Username is taken"))
                } else {
                    step = 1 // 回到邮箱步骤，原地换邮箱重试
                }
            default:
                break
            }
        }
    }

    private func mapError(_ e: APIError) -> String {
        switch e.code {
        case "EMAIL_TAKEN":
            return L10n("This email is already registered. Log in with it instead, or use another email.")
        case "USERNAME_TAKEN":
            return L10n("This username is taken. Try a different one.")
        case "CODE_INVALID":
            return L10n("The verification code is incorrect. Check it and try again.")
        case "CODE_EXPIRED":
            return L10n("The verification code has expired. Send a new code.")
        case "RATE_LIMITED":
            return L10n("Too many attempts. Wait a moment and try again.")
        case "EMAIL_NOT_VERIFIED":
            return L10n("Email not verified. Send a new code and verify to continue.")
        default:
            return e.message.isEmpty ? L10n("Something went wrong. Please try again.") : e.message
        }
    }

    // MARK: - UI helpers

    private func fieldLabel(_ text: String) -> some View {
        Text(text)
            .font(PP.font(12, .semibold)).foregroundColor(PP.textMid)
    }

    private func errorBanner(_ message: String) -> some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: "exclamationmark.circle.fill")
                .font(.system(size: 13)).foregroundColor(PP.red)
            Text(message)
                .font(PP.font(12)).foregroundColor(PP.red)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PP.red.opacity(0.10).clipShape(RoundedRectangle(cornerRadius: 10)))
        .accessibilityIdentifier("auth.error")
    }

    private func ruleRow(_ text: String, _ ok: Bool) -> some View {
        HStack(spacing: 5) {
            Image(systemName: ok ? "checkmark.circle.fill" : "circle")
                .font(.system(size: 9)).foregroundColor(ok ? PP.green : PP.textLow)
            Text(text).font(PP.font(10)).foregroundColor(ok ? PP.textMid : PP.textLow)
        }
    }

    private func successRow(_ label: String, _ value: String) -> some View {
        HStack {
            Text(label).font(PP.font(12)).foregroundColor(PP.textLow)
            Spacer()
            Text(value).font(PP.font(12, .semibold)).foregroundColor(PP.textHi)
        }
    }

    // MARK: - QA（仅 DEBUG 截图；正常用户不影响）

    private func applyQAIfNeeded() {
        #if DEBUG
        let env = ProcessInfo.processInfo.environment
        guard env["PP_QA_ACCOUNT_SHEET"] == "1" else { return }
        if email.isEmpty { email = "qa@example.com" }
        if code.isEmpty { code = "123456" }
        if username.isEmpty { username = "shovon" }
        if password.isEmpty { password = "Abcd1234" }
        if confirmPassword.isEmpty { confirmPassword = password }
        codeSent = true
        codeDeliveryLog = true
        codeCooldown = 42
        usernameState = .available
        successEmail = email
        successUsername = username
        if let raw = env["PP_QA_ACCOUNT_STEP"], let n = Int(raw) {
            step = min(max(n, 1), 3)
        }
        if let code = env["PP_QA_ACCOUNT_ERROR"], !code.isEmpty {
            errorCode = code
            let mapped = mapError(APIError(code: code, message: ""))
            if code == "CODE_INVALID" || code == "CODE_EXPIRED" || code == "EMAIL_NOT_VERIFIED" {
                step = 1
            } else if code == "USERNAME_TAKEN" {
                usernameState = .taken(L10n("Username is taken"))
                step = 2
            } else if code == "EMAIL_TAKEN" {
                step = 1
            } else {
                step = 2
            }
            // 字段 onChange 会清空 errorMessage；QA 态在其后再落一次。
            Task { @MainActor in
                try? await Task.sleep(nanoseconds: 500_000_000)
                errorMessage = mapped
            }
        }
        #endif
    }
}
