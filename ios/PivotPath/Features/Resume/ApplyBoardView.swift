// ApplyBoardView.swift — 去投递面板（v3.8）：导出简历 → 拿着深挖生成的岗位搜索词 → 直达招聘网站职位列表。
// 动线：①选方向（默认报告首选方向）②选/改搜索词（来自 S11 提示词返回的 job_keywords）③挑平台打开职位列表 ④上传导出的简历并投递。
import SwiftUI
import UIKit

// MARK: - 招聘平台（搜索 URL 模板；全部走 Safari 打开，不内嵌 WebView——用户自带登录态）

struct JobPlatform: Identifiable {
    let name: String
    let tint: Color
    let note: String
    let build: (String) -> URL?

    var id: String { name }

    /// 全国口径的职位搜索 URL（query 为搜索词）
    static let all: [JobPlatform] = [
        JobPlatform(name: L10n("BOSS direct recruitment"), tint: Color(red: 0.30, green: 0.78, blue: 0.47), note: L10n("Largest number of positions·Direct chat"),
                    build: { q in
                        let e = q.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? q
                        return URL(string: "https://www.zhipin.com/web/geek/job?query=\(e)&city=100010000")
                    }),
        JobPlatform(name: L10n("Liepin"), tint: PP.accentText, note: L10n("Mid- to high-end, many headhunters"),
                    build: { q in
                        let e = q.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? q
                        return URL(string: "https://www.liepin.com/zhaopin/?key=\(e)")
                    }),
        JobPlatform(name: L10n("Zhaopin"), tint: PP.blue, note: L10n("School recruitment and social recruitment"),
                    build: { q in
                        let e = q.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? q
                        return URL(string: "https://sou.zhaopin.com/?kw=\(e)")
                    }),
        JobPlatform(name: L10n("A worry-free future"), tint: PP.yellow, note: L10n("There are many traditional large factories"),
                    build: { q in
                        let e = q.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? q
                        return URL(string: "https://we.51job.com/pc/search?keyword=\(e)&searchType=1&jobArea=000000")
                    }),
        JobPlatform(name: L10n("Pull hook"), tint: Color(red: 0.36, green: 0.80, blue: 0.46), note: L10n("Internet circle"),
                    build: { q in
                        let e = q.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? q
                        return URL(string: "https://www.lagou.com/jobs/list_\(e)?px=default")
                    }),
        JobPlatform(name: L10n("LinkedIn"), tint: Color(red: 0.20, green: 0.47, blue: 0.85), note: L10n("Foreign companies·overseas"),
                    build: { q in
                        let e = q.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? q
                        return URL(string: "https://www.linkedin.com/jobs/search/?keywords=\(e)")
                    }),
    ]
}

// MARK: - 去投递面板

struct ApplyBoardView: View {
    let dig: DigReport
    /// 入口带入的预选方向（方向详情页进来直接锁定该方向）
    var preselect: Int = 0

    @Environment(\.dismiss) private var dismiss
    @State private var dirIndex: Int = 0
    @State private var query = ""              // 当前搜索词（可编辑）
    @State private var copied = false

    private var dir: DigReport.DirectionCard? {
        let ds = dig.directions
        guard !ds.isEmpty else { return nil }
        return ds[min(max(dirIndex, 0), ds.count - 1)]
    }

    /// 该方向可用搜索词：job_keywords 优先；旧报告（无该字段）本地兜底——从方向标题剥掉路线类后缀
    private var keywords: [String] {
        if let kws = dir?.job_keywords, !kws.isEmpty { return kws }
        guard let t = dir?.title else { return [] }
        let stripped = t
            .replacingOccurrences(of: "路线", with: "")
            .replacingOccurrences(of: "方向", with: "")
            .replacingOccurrences(of: "深耕当前", with: "")
            .replacingOccurrences(of: "的", with: "")
            .replacingOccurrences(of: "型", with: "")
            .trimmingCharacters(in: .whitespaces)
        let fallback = stripped.count >= 2 ? stripped : t
        return [fallback]
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    stepsCard
                    if dig.directions.count > 1 { directionPicker }
                    keywordCard
                    platformGrid
                    uploadTip
                }
                .padding(16)
            }
            .background(PP.bg.ignoresSafeArea())
            // v3.9.16：键盘修复三件套（搜索词输入）
            .scrollDismissesKeyboard(.interactively)
            .ppDismissKeyboardOnTap()
            .ppKeyboardDismissBar()
            .navigationTitle(L10n("Go to application"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(L10n("Close")) { dismiss() } }
            }
        }
                .onAppear {
            dirIndex = min(max(preselect, 0), max(dig.directions.count - 1, 0))
            if query.isEmpty { query = keywords.first ?? "" }
        }
        .onChange(of: dirIndex) { _ in
            query = keywords.first ?? ""   // 换方向重置搜索词
        }
    }

    // MARK: 三步说明

    private var stepsCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            Label(L10n("Submit your resume in four steps"), systemImage: "paperplane.fill")
                .font(PP.font(15, .bold)).foregroundColor(PP.textHi)
            Text(L10n("① Export and save the resume file on the \"1+1 Resume Available\" page (current direction enhanced version / switch to customized version) → ② Select the direction and position search terms (the roundtable review is generated based on your resume) → ③ Open the job list of the recruitment platform → ④ Upload your resume on the platform and submit it."))
                .font(PP.font(12)).foregroundColor(PP.textMid)
                .lineSpacing(3)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .modifier(PP.cardBG())
    }

    // MARK: 方向选择

    private var directionPicker: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(L10n("Choose a direction (search words follow the direction)"))
                .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    ForEach(Array(dig.directions.enumerated()), id: \.offset) { i, d in
                        Button {
                            dirIndex = i
                        } label: {
                            Text("#\(i + 1) \(shortTitle(d.title))")
                                .font(PP.font(12, .semibold))
                                .foregroundColor(dirIndex == i ? PP.onAccent : PP.textMid)
                                .padding(.horizontal, 12)
                                .padding(.vertical, 8)
                                .background((dirIndex == i ? PP.accent : PP.bgCardHi)
                                    .clipShape(Capsule()))
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
        }
        .modifier(PP.cardBG())
    }

    // MARK: 搜索词

    private var keywordCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text(L10n("Job search terms"))
                    .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
                Spacer()
                if dir?.job_keywords?.isEmpty == false {
                    PPBadge(text: L10n("Roundtable generation"), tint: PP.green)
                } else {
                    PPBadge(text: L10n("Local know-how"), tint: PP.textLow)
                }
            }
            // 可选词 chips
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    ForEach(keywords, id: \.self) { kw in
                        Button {
                            query = kw
                        } label: {
                            Text(kw)
                                .font(PP.font(12, .semibold))
                                .foregroundColor(query == kw ? PP.onAccent : PP.textHi)
                                .padding(.horizontal, 12)
                                .padding(.vertical, 7)
                                .background((query == kw ? PP.accent : PP.bgCardHi)
                                    .clipShape(Capsule()))
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
            // 可手改
            HStack(spacing: 8) {
                TextField(L10n("Search terms (can be changed to your target position name)"), text: $query)
                    .font(PP.font(14))
                    .padding(11)
                    .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 11)))
                Button {
                    UIPasteboard.general.string = query
                    copied = true
                    DispatchQueue.main.asyncAfter(deadline: .now() + 1.4) { copied = false }
                } label: {
                    Label(copied ? L10n("Copied") : L10n("Copy"), systemImage: copied ? "checkmark" : "doc.on.doc")
                        .font(PP.font(12, .semibold)).foregroundColor(PP.accentText)
                        .padding(10)
                        .background(PP.accentSoft.clipShape(RoundedRectangle(cornerRadius: 11)))
                }
                .buttonStyle(.plain)
            }
            Text(L10n("The search terms come from your resume keywords - submit a 1+1 resume in this direction. The positions searched for with these words are the pools for which you are qualified."))
                .font(PP.font(11)).foregroundColor(PP.textLow)
                .lineSpacing(2)
        }
        .modifier(PP.cardBG())
    }

    // MARK: 平台网格

    private var platformGrid: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(L10n("Open job listing"))
                .font(PP.font(13, .semibold)).foregroundColor(PP.textMid)
            LazyVGrid(columns: [GridItem(.flexible(), spacing: 10), GridItem(.flexible(), spacing: 10)], spacing: 10) {
                ForEach(JobPlatform.all) { p in
                    Button {
                        open(p)
                    } label: {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(p.name)
                                .font(PP.font(15, .bold)).foregroundColor(p.tint)
                            Text(p.note)
                                .font(PP.font(11)).foregroundColor(PP.textMid)
                            Label(L10n("Search \"{0}\"", query.isEmpty ? L10n("Job word") : query), systemImage: "magnifyingglass")
                                .font(PP.font(10)).foregroundColor(PP.textLow)
                                .lineLimit(1)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(12)
                        .background(PP.bgCardHi.clipShape(RoundedRectangle(cornerRadius: 13)))
                        .overlay(RoundedRectangle(cornerRadius: 13).stroke(p.tint.opacity(0.35), lineWidth: 1))
                    }
                    .buttonStyle(.plain)
                    .disabled(query.trimmingCharacters(in: .whitespaces).isEmpty)
                }
            }
        }
        .modifier(PP.cardBG())
    }

    private var uploadTip: some View {
        Label(L10n("After opening: Select a city/log in on the web page → Upload the newly exported resume → Apply to the job list. Multi-platform same-word search covers the entire competent pool."),
              systemImage: "lightbulb.fill")
            .font(PP.font(11)).foregroundColor(PP.textLow)
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(PP.yellow.opacity(0.10).clipShape(RoundedRectangle(cornerRadius: 12)))
    }

    // MARK: 动作

    private func open(_ platform: JobPlatform) {
        let q = query.trimmingCharacters(in: .whitespaces)
        guard !q.isEmpty, let url = platform.build(q) else { return }
        UIApplication.shared.open(url)
    }

    private func shortTitle(_ t: String) -> String {
        t.count > 10 ? String(t.prefix(10)) + "…" : t
    }
}
