// JobApplicationsView.swift — r75 投递记录（状态可改）。
// GET /api/job-applications；POST /api/jobs/{id}/apply {status}
import SwiftUI

struct JobApplicationsView: View {
    @State private var rows: [JobApplicationRow] = []
    @State private var loading = false
    @State private var error: String?
    @State private var updatingID: String?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text(L10n("Applications"))
                        .font(PP.font(24, .bold)).foregroundColor(PP.textHi)
                    Spacer()
                    if loading { ProgressView().controlSize(.mini).tint(PP.accentText) }
                }
                Text(L10n("Roles you marked as applied, with the variant resume used."))
                    .font(PP.font(11)).foregroundColor(PP.textMid)
                if let error {
                    Text(error).font(PP.font(12)).foregroundColor(PP.red)
                    Button(L10n("Retry")) { Task { await load() } }
                        .font(PP.font(12, .semibold)).foregroundColor(PP.accentText).buttonStyle(.plain)
                }
                if !loading && rows.isEmpty {
                    Text(L10n("No applications yet. Generate a variant, apply on the company site, then mark it applied."))
                        .font(PP.font(12)).foregroundColor(PP.textMid)
                        .padding(.top, 20)
                }
                ForEach(rows) { row in
                    applicationRow(row)
                }
            }
            .padding(.horizontal, 20)
            .padding(.top, 8)
            .padding(.bottom, PPTabBar.contentInset)
        }
        .background(PP.bg.ignoresSafeArea())
        .navigationTitle("")
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .refreshable { await load() }
    }

    private func applicationRow(_ row: JobApplicationRow) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                Text(row.company?.isEmpty == false ? (row.company ?? "") : L10n("The company is not marked"))
                    .font(PP.font(14, .semibold)).foregroundColor(PP.textHi)
                    .lineLimit(1)
                Text("· " + (row.title ?? L10n("Roles")))
                    .font(PP.font(13)).foregroundColor(PP.textMid).lineLimit(1)
                Spacer(minLength: 4)
                Menu {
                    ForEach([("applied", L10n("Applied")), ("interviewing", L10n("Interviewing")),
                             ("offer", L10n("Offer")), ("rejected", L10n("Rejected"))], id: \.0) { pair in
                        Button(pair.1) { Task { await update(row, status: pair.0) } }
                    }
                } label: {
                    Text(row.statusLabel)
                        .font(PP.font(9, .semibold)).foregroundColor(PP.accentText)
                        .padding(.horizontal, 7).padding(.vertical, 3)
                        .background(PP.accentSoft.clipShape(Capsule()))
                }
            }
            HStack(spacing: 8) {
                Text(row.applied_at.map { shortDate($0) } ?? L10n("Time unknown"))
                    .font(PP.font(10)).foregroundColor(PP.textLow)
                if let v = row.variant_label, !v.isEmpty {
                    Text(L10n("Variant · {0}", v)).font(PP.font(9)).foregroundColor(PP.textLow).lineLimit(1)
                } else if let vid = row.variant_history_id, !vid.isEmpty {
                    Text(L10n("Variant resume attached")).font(PP.font(9)).foregroundColor(PP.textLow)
                }
                Spacer(minLength: 0)
                if updatingID == row.rowID {
                    ProgressView().controlSize(.mini)
                }
            }
        }
        .padding(12)
        .background(PP.bgCard.clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous)))
        .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).strokeBorder(PP.hairline, lineWidth: 1))
        .accessibilityIdentifier("jobs.application.\(row.rowID)")
    }

    private func shortDate(_ iso: String) -> String {
        guard let d = ISO8601DateFormatter().date(from: iso) else { return String(iso.prefix(10)) }
        let f = DateFormatter(); f.dateFormat = "MMM d"
        return f.string(from: d)
    }

    private func load() async {
        if ProcessInfo.processInfo.environment["PP_QA_JOBS_APPLICATIONS"] == "1" {
            rows = JobApplicationsQA.rows()
            error = nil
            return
        }
        loading = true; error = nil
        let r = await JobAPI.shared.applications()
        loading = false
        switch r {
        case .ok(let box): rows = box.all
        case .fail(let e): error = e.message
        }
    }

    private func update(_ row: JobApplicationRow, status: String) async {
        guard let id = row.job_id, !id.isEmpty else { return }
        updatingID = row.rowID
        if ProcessInfo.processInfo.environment["PP_QA_JOBS_APPLICATIONS"] == "1" {
            if let i = rows.firstIndex(where: { $0.rowID == row.rowID }) { rows[i].status = status }
            updatingID = nil
            return
        }
        _ = await JobAPI.shared.apply(jobID: id, status: status)
        updatingID = nil
        await load()
    }
}

enum JobApplicationsQA {
    static func rows() -> [JobApplicationRow] {
        let json = """
        {"applications":[
          {"id":"qa-app-1","job_id":"qa-stripe","company":"Stripe","title":"Backend Engineer","status":"applied","applied_at":"2026-11-24T08:00:00Z","variant_label":"Stripe backend variant"},
          {"id":"qa-app-2","job_id":"qa-ramp","company":"Ramp","title":"Software Engineer","status":"interviewing","applied_at":"2026-11-22T08:00:00Z","variant_label":"Ramp variant"},
          {"id":"qa-app-3","job_id":"qa-anthropic","company":"Anthropic","title":"Product Manager, API","status":"offer","applied_at":"2026-11-20T08:00:00Z","variant_label":"Anthropic PM variant"},
          {"id":"qa-app-4","job_id":"qa-openai","company":"OpenAI","title":"Product Manager","status":"rejected","applied_at":"2026-11-18T08:00:00Z","variant_label":"OpenAI PM variant"}
        ]}
        """
        guard let d = json.data(using: .utf8),
              let box = try? JSONDecoder().decode(JobApplicationsBox.self, from: d) else { return [] }
        return box.all
    }
}
