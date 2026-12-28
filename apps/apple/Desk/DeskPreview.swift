import SwiftUI

struct DeskPreview: View {
  @EnvironmentObject private var model: DeskModel
  @Environment(\.scenePhase) private var phase
  let route: DeskRoute
  @State private var data = Value.none
  @State private var failed = false
  @State private var transferring = false
  @State private var retry = 0
  private var thread: Value { data["thread"] }
  private var mayTransfer: Bool {
    model.dutyState["supervisor"].flag && model.capabilities.contains("transfer")
      && thread["assigned"].flag && !thread["closed"].flag && !thread["mine"].flag
      && !thread["owner_id"].string.isEmpty
  }

  var body: some View {
    List {
      if failed {
        Button(tr("同步失败，点此重试")) { retry += 1 }
      } else if thread.id.isEmpty {
        ProgressView()
      } else {
        Section {
          Label(tr("只读预览"), systemImage: "eye")
          if thread["closed"].flag {
            Text(tr("会话已结束"))
          } else if thread["assigned"].flag {
            Text(tr("接待坐席 {0}", thread["owner"].string))
          } else if thread["state"].string == "ai" {
            Text(tr("AI 接待中"))
          } else {
            Text(tr("等待接单"))
          }
        } footer: {
          Text(tr("显示本轮最近 8 条消息，预览不会标为已读。"))
        }
        DeskTranscript(messages: data["messages"].items)
      }
    }
    .navigationTitle(route.label).navigationBarTitleDisplayMode(.inline)
    .safeAreaInset(edge: .bottom) {
      if !failed && !thread.id.isEmpty && !thread["closed"].flag {
        if mayTransfer {
          Button(tr("转交会话")) { transferring = true }
            .buttonStyle(.borderedProminent).padding()
        } else if !thread["assigned"].flag && model.dutyState["seat_enabled"].flag {
          Button {
            let current = thread
            Task { await model.receive(current) }
          } label: {
            Text(thread["state"].string == "ai" ? tr("人工接管") : tr("接单"))
              .frame(maxWidth: .infinity)
          }.buttonStyle(.borderedProminent).disabled(model.busy).padding().background(
            .regularMaterial)
        }
      }
    }
    .sheet(isPresented: $transferring) {
      DeskTransferView(
        api: model.api, thread: thread,
        done: {
          transferring = false
          if model.path.last == route { model.path = [] }
        })
    }
    .task(id: phase == .active && !transferring ? retry : nil) {
      guard phase == .active, !transferring else { return }
      for await _ in await model.api.deskEvents() {
        if Task.isCancelled { return }
        let generation = model.sessionGeneration
        do {
          let page = try await model.api.call("deskPreview", ["id": .string(route.id)])
          guard !Task.isCancelled, generation == model.sessionGeneration, model.path.last == route
          else { return }
          let current = page["thread"]
          guard current.id == route.id else { throw Failure("invalid_input") }
          if current["mine"].flag && !current["closed"].flag {
            model.open(current)
            return
          }
          data = page
          failed = false
        } catch {
          guard !Task.isCancelled, generation == model.sessionGeneration else { return }
          failed = true
          data = .none
          if let fault = error as? Failure, ["unauthorized", "forbidden"].contains(fault.code) {
            if model.path.last == route { model.path = [] }
            model.failure(error)
          }
          return
        }
      }
    }
  }
}

struct DeskTranscript: View {
  let messages: [Value]
  private func sender(_ message: Value) -> String {
    switch message["source"].string {
    case "system": tr("系统")
    case "ai": tr("AI 助手")
    case "human": message.name.isEmpty ? tr("客服") : message.name
    default: tr("用户")
    }
  }
  var body: some View {
    ForEach(messages.indices, id: \.self) { index in
      let message = messages[index]
      VStack(alignment: .leading, spacing: 6) {
        HStack {
          Text(sender(message))
          Spacer()
          Text(
            Date(timeIntervalSince1970: Double(message["at"].int)),
            format: .dateTime.month().day().hour().minute())
        }.font(.caption).foregroundStyle(.secondary)
        Text(message["text"].string)
      }
    }
  }
}
