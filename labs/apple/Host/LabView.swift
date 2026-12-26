import SwiftUI

struct LabView: View {
    @StateObject private var model = LabModel()
    var body: some View {
        if #available(iOS 16, *) {
            NavigationStack { content }
        } else {
            NavigationView { content }.navigationViewStyle(.stack)
        }
    }

    private var content: some View {
        List {
            Section("测试范围") {
                Label("本机签名与局域网收发", systemImage: "key")
                Label("独立的 VPN 扩展", systemImage: "network")
                Text("请先断开其他 VPN。扩展只接收测试地址的流量，不接管默认网络。测试完成后将停止并移除临时配置。")
                    .font(.callout)
                    .foregroundStyle(.secondary)
            }
            Section("测试记录") {
                if model.running { ProgressView("正在检测") }
                Text(model.status)
                    .textSelection(.enabled)
                    .accessibilityIdentifier("lab-result")
            }
            Section {
                Button {
                    Task { await model.run() }
                } label: { Label("开始检测", systemImage: "play.fill") }.disabled(model.running)
            }
        }
        .navigationTitle("FastCat Lab")
        .task {
            if ProcessInfo.processInfo.arguments.contains("--accept") {
                await model.run()
            }
        }
    }
}
