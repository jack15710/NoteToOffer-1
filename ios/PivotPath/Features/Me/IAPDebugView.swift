// IAPDebugView.swift — r71 IAP（StoreKit 2）隐藏调试页（DEBUG only）。
//
// 口径：App 内**不新增任何购买入口**；本页只在「我的 → 账号/权益」的 DEBUG 分支出现，
// 用于 StoreKit Configuration 的购买/恢复/验签联调。后台 iap_enabled 打开后，
// 由以后正式 UI 复用同一套 StoreKitManager（本页不进入生产路径）。
#if DEBUG
import SwiftUI

struct IAPDebugView: View {
    @EnvironmentObject var app: AppState
    @StateObject private var store = StoreKitManager.shared
    @State private var busyProductID: String?
    @State private var status: String?

    var body: some View {
        List {
            Section {
                Text("DEBUG only — StoreKit 2 sandbox / StoreKit Configuration. No production entry.")
                    .font(PP.font(11)).foregroundColor(PP.textLow)
                HStack {
                    Text("iap_enabled").font(PP.font(13))
                    Spacer()
                    Text(store.serverEnabled ? "ON" : "OFF")
                        .font(PP.font(12, .semibold))
                        .foregroundColor(store.serverEnabled ? PP.green : PP.textLow)
                }
                HStack {
                    Text("configured").font(PP.font(13))
                    Spacer()
                    Text(store.serverConfigured ? "YES" : "NO")
                        .font(PP.font(12, .semibold))
                        .foregroundColor(store.serverConfigured ? PP.green : PP.red)
                }
                Button("Refresh server products") {
                    Task { await store.loadServerProducts() }
                }
            }

            Section("Server products") {
                if store.serverProducts.isEmpty {
                    Text("No products (or not signed in).").foregroundColor(PP.textLow)
                }
                ForEach(store.serverProducts) { p in
                    VStack(alignment: .leading, spacing: 4) {
                        Text(p.name.isEmpty ? p.sku : p.name).font(PP.font(14, .semibold))
                        Text("\(p.productID) → \(p.sku)").font(PP.font(10)).foregroundColor(PP.textLow)
                        HStack {
                            Text(localPrice(p.productID) ?? "—")
                                .font(PP.font(12)).foregroundColor(PP.textMid)
                            Spacer()
                            Button {
                                Task { await buy(p) }
                            } label: {
                                if busyProductID == p.productID {
                                    ProgressView()
                                } else {
                                    Text("Buy")
                                }
                            }
                            .buttonStyle(.bordered)
                            .disabled(busyProductID != nil)
                        }
                    }
                    .padding(.vertical, 2)
                }
            }

            Section {
                Button("Restore purchases") {
                    Task {
                        status = "Restoring…"
                        await store.restore()
                        await app.loadPaywall()
                        status = store.lastError == nil ? "Restore submitted" : store.lastError
                    }
                }
                if let status {
                    Text(status).font(PP.font(12)).foregroundColor(PP.textLow)
                }
                if let e = store.lastError {
                    Text(e).font(PP.font(12)).foregroundColor(PP.red)
                }
                if let sku = store.lastVerifiedSKU {
                    Text("Last verified: \(sku)").font(PP.font(12)).foregroundColor(PP.green)
                }
            }
        }
        .navigationTitle("IAP (debug)")
        .navigationBarTitleDisplayMode(.inline)
        .task {
            await store.load()
            await store.loadServerProducts()
        }
    }

    private func localPrice(_ productID: String) -> String? {
        store.displayPrice(productID: productID)
    }

    private func buy(_ p: IAPProductItem) async {
        busyProductID = p.productID
        status = nil
        let ok = await store.purchase(productID: p.productID)
        if ok {
            // 购买成功后刷新权益（服务端验签已发；客户端重拉 tier/额度）。
            await app.loadPaywall()
            status = "Verified & granted: \(store.lastVerifiedSKU ?? p.sku)"
        } else {
            status = store.lastError ?? "Purchase failed"
        }
        busyProductID = nil
    }
}
#endif
