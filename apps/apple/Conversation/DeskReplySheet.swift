#if FCP_DESK
  import SwiftUI

  enum DeskTool: String, Identifiable {
    case replies, knowledge, assistant, summary, transfer, diagnosis, settings
    var id: String { rawValue }
    var title: String {
      switch self {
      case .replies: tr("快捷回复")
      case .knowledge: tr("检索知识")
      case .assistant: tr("AI 草稿")
      case .summary: tr("会话摘要")
      case .diagnosis: tr("VPN 排查")
      case .transfer: tr("转交会话")
      case .settings: tr("会话设置")
      }
    }
  }

  // Every path ends in an editable local draft. The operator is the only
  // person who can send it, including after a suggestion or model failure.
  struct DeskReplySheet: View {
    let api: API
    let thread: Value
    let tool: DeskTool
    let insert: (String, Value) -> Bool

    @Environment(\.dismiss) private var dismiss
    @State private var query = ""
    @State private var filter = ""
    @State private var choices = [Value]()
    @State private var categories = [String]()
    @State private var results = [Value]()
    @State private var suggested = [Value]()
    @State private var answer = Value.none
    @State private var partial = ""
    @State private var generation: Task<Void,Never>?
    @State private var busy = false
    @State private var searched = false
    @State private var more = false
    @State private var warning = ""
    @State private var revision = 0
    @State private var tooLong = false

    private var term: String { query.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var agent: Value? { choices.first { $0.id == filter } }
    private var canSearch: Bool {
      switch tool {
      case .replies: term.utf8.count <= 200
      case .assistant: agent != nil && !term.isEmpty && term.count <= 1500
      default: !term.isEmpty && term.count <= 1000
      }
    }

    var body: some View {
      NavigationContainer {
        List {
          Section {
            controls
            if busy { ProgressView() }
            if busy && tool == .assistant {
              Text(partial)
              Button(tr("停止生成")) { generation?.cancel() }
            }
            if !warning.isEmpty {
              Text(warning).font(.footnote).foregroundStyle(.secondary)
              Button(tr("重试")) { revision += 1 }
            }
          }
          if tool == .replies && term.isEmpty && filter.isEmpty && !suggested.isEmpty {
            Section(tr("推荐回复")) {
              ForEach(suggested, id: \.id) { row($0) }
            }
          }
          if !answer["text"].string.isEmpty {
            Section(tr("请核对后再发送")) {
              if answer["fallback"].flag { Text(tr("已使用备用模型")).font(.footnote) }
              TextEditor(text:$partial).frame(minHeight:120)
              Button(tr("填入草稿")) {
                if insert(partial,.none) { dismiss() } else { tooLong = true }
              }.disabled(partial.isEmpty || busy)
            }
          }
          if !results.isEmpty {
            Section(tool == .assistant ? tr("参考资料") : tr("可用内容")) {
              ForEach(results, id: \.referenceKey) { row($0) }
              if more { Button(tr("加载更多")) { Task { await search(append: true) } }.disabled(busy) }
            }
          } else if !busy && searched && warning.isEmpty && tool != .assistant {
            Text(tr("没有匹配的内容")).foregroundStyle(.secondary)
          }
        }
        .navigationTitle(tool.title).navigationBarTitleDisplayMode(.inline)
        .toolbar {
          ToolbarItem(placement: .cancellationAction) {
            Button(tr("关闭")) { dismiss() }
          }
        }
      }
      .task(id: revision) { await load() }
      .onValueChange(filter) { _, _ in
        reset()
        if tool == .replies { Task { await search() } }
      }
      .onValueChange(query) { _, _ in reset() }
      .alert(tr("草稿过长，请先精简内容"), isPresented: $tooLong) { Button(tr("确定")) {} }
    }

    @ViewBuilder private var controls: some View {
      Group {
        if tool == .assistant {
          if !choices.isEmpty {
            Picker(tr("智能体"), selection: $filter) {
              ForEach(choices, id: \.id) { Text($0.name).tag($0.id) }
            }
            Text(tr("仅填写脱敏后的问题。问题和匹配的知识片段会发送给所选模型，聊天记录不会自动提交。"))
              .font(.footnote).foregroundStyle(.secondary)
            TextEditor(text: $query).frame(minHeight: 90).accessibilityLabel(tr("问题摘要"))
          } else if !busy && warning.isEmpty {
            Text(tr("暂无已启用的智能体，请使用快捷回复或检索知识。"))
          }
        } else {
          if tool == .replies && !categories.isEmpty {
            Picker(tr("分类"), selection: $filter) {
              Text(tr("全部分类")).tag("")
              ForEach(categories, id: \.self) { Text($0).tag($0) }
            }
          }
          TextField(tr("输入关键词"), text: $query).submitLabel(.search)
            .onSubmit { Task { await search() } }
        }
        if tool != .assistant || !choices.isEmpty {
          Button(tool == .assistant ? tr("生成草稿") : tr("搜索")) { generation = Task { await search() } }
            .onDisappear { if tool == .assistant && busy { generation?.cancel() } }
            .disabled(!canSearch)
        }
      }.disabled(busy)
    }

    @ViewBuilder private func row(_ item: Value) -> some View {
      VStack(alignment: .leading, spacing: 7) {
        let heading = item.name.isEmpty ? item["title"].string : item.name
        if !heading.isEmpty { Text(heading).font(.subheadline.bold()) }
        if item["score"].int > 0 { Text("匹配得分 \(item["score"].int)").font(.caption) }
        fill(item["body"].string, source: item)
      }
    }

    @ViewBuilder private func fill(_ body: String, source: Value) -> some View {
      Text(body).textSelection(.enabled)
      Button(tr("填入草稿")) {
        let keys = ["{套餐名称}", "{到期时间}", "{剩余流量}", "{设备数量}", "{设备上限}"]
        if !keys.contains(where: { body.contains($0) }) {
          if insert(body, source) { dismiss() } else { tooLong = true }
          return
        }
        busy = true
        Task {
          defer { busy = false }
          do {
            let info = try await api.call("deskContext", ["id": thread["id"]])
            let p = info["profile"]
            guard info["round"].int == thread["round"].int, !p["plan"].string.isEmpty else {
              warning = "无法核对当前会员资料，请手动回复"
              return
            }
            let expires = p["expires"].int
            let expiry = expires > 0 ? Date(timeIntervalSince1970: Double(expires)).formatted() : "尚未开通"
            let bytes = ByteCountFormatter.string(fromByteCount: Int64(p["remaining"].int), countStyle: .binary)
            let values = [p["plan"].string, expiry, bytes, String(p["devices"].int), p["limit"].int == 0 ? "不限" : String(p["limit"].int)]
            let text = zip(keys, values).reduce(body) { $0.replacingOccurrences(of: $1.0, with: $1.1) }
            if insert(text, .none) { dismiss() } else { tooLong = true }
          } catch { warning = error.localizedDescription }
        }
      }.buttonStyle(.borderless).disabled(busy || body.isEmpty)
    }

    private func reset() {
      searched = false
      more = false
      answer = .none
      results = []
      warning = ""
    }
    private func load() async {
      reset()
      switch tool {
      case .assistant:
        busy = true
        defer { busy = false }
        do {
          choices = try await api.call("aiOptions").items
          if agent == nil { filter = choices.first?.id ?? "" }
          if !term.isEmpty {
            busy = false
            await search()
          }
        } catch { warning = error.localizedDescription }
      case .replies:
        await search()
        guard !Task.isCancelled else { return }
        if let names = try? await api.call("replyCategories") {
          categories = names.items.map(\.string).filter { !$0.isEmpty }
          if !categories.contains("未分类") { categories.append("未分类") }
        }
        if let picks = try? await api.call("suggest", ["thread": thread["id"]]) {
          suggested = picks.items
        }
      case .knowledge: if !term.isEmpty { await search() }
      default: break
      }
    }

    private func search(append: Bool = false) async {
      guard !busy, canSearch else { return }
      busy = true
      if !append { reset() }
      defer { busy = false }
      do {
        switch tool {
        case .replies:
          var conditions: [Value] = [.object(["field": "kind", "op": "=", "value": "reply"])]
          if !term.isEmpty {
            conditions.append(
              .object(["field": "query", "op": "contains", "value": .string(term)]))
          }
          if !filter.isEmpty {
            conditions.append(.object(["field": "category", "op": "=", "value": .string(filter)]))
          }
          let page = try await api.call(
            "snippets", ["conditions": .array(conditions), "offset": .number(results.count)])
          let existing = Set(results.map(\.id))
          let rows = page["items"].items.filter { !existing.contains($0.id) }
          results += rows
          more = !rows.isEmpty && results.count < page["total"].int
        case .knowledge:
          // Use a local text search, never disclose the search terms to an embedding provider.
          results = try await api.call(
            "aiRetrieve", ["question": .string(term), "mode": "bm25", "limit": 6]
          ).items
        case .assistant:
          guard let agent else { return }
          partial = ""
          _ = try await api.call(
            "draftStart",
            [
              "thread": thread["id"], "agent": agent["id"], "revision": agent["revision"],
              "question": .string(term),
            ])
          while !Task.isCancelled {
            let event = try await api.call("draftNext")
            if event["waiting"].flag {
              try await Task.sleep(nanoseconds:100_000_000)
              continue
            }
            if !event["delta"].string.isEmpty { partial += event["delta"].string; continue }
            let result = event["answer"]
            guard !result["text"].string.isEmpty else { throw Failure("ai_failed") }
            answer = result
            partial = result["text"].string
            results = result["sources"].items
            break
          }
          _ = try? await api.call("draftCancel")
        default: return
        }
        searched = true
      } catch {
        if tool == .assistant { _ = try? await api.call("draftCancel") }
        if Task.isCancelled { return }
        warning =
          (error as? Failure)?.code == "ai_disabled"
          ? tr("智能体暂不可用，请使用人工回复。") : error.localizedDescription
      }
    }
  }

  extension Value {
    fileprivate var referenceKey: String {
      id.isEmpty ? self["document"].string + "/" + String(self["chunk"].int) : id
    }
  }
#endif

#if FCP_DESK
struct DeskCaseEditor: View {
  let api: API
  let initial: Value
  @Environment(\.dismiss) private var dismiss
  @State private var subject = ""
  @State private var progress = "active"
  @State private var priority = 1
  @State private var due = Date().addingTimeInterval(3600)
  @State private var revision = 0
  @State private var busy = false
  @State private var issue = ""
  var body: some View {
    NavigationContainer {
      Form {
        TextField(tr("会话主题"), text: $subject)
        Picker(tr("优先级"), selection: $priority) {
          Text(tr("低优先级")).tag(0)
          Text(tr("普通")).tag(1)
          Text(tr("重要")).tag(2)
          Text(tr("紧急")).tag(3)
        }
        Picker(tr("处理进度"), selection: $progress) {
          Text(tr("接待中")).tag("active")
          Text(tr("待用户回复")).tag("customer")
          Text(tr("待跟进")).tag("follow")
          Text(tr("已解决")).tag("resolved")
        }
        if progress == "follow" { DatePicker(tr("跟进时间"), selection: $due, in: Date()...) }
        if !issue.isEmpty { Text(issue).foregroundStyle(.red) }
        Button(tr("保存设置")) {
          busy = true
          Task {
            defer { busy = false }
            do {
              _ = try await api.call("deskCase", ["id":initial["id"],"round":initial["round"],"revision":.number(revision),"subject":.string(subject),"progress":.string(progress),"priority":.number(priority),"due":.number(Int(due.timeIntervalSince1970))])
              dismiss()
            } catch {
              issue = (error as? Failure)?.code == "conflict" ? tr("会话已更新，请关闭后重新打开。") : error.localizedDescription
            }
          }
        }.disabled(busy || revision == 0 || subject.count > 80 || (progress == "follow" && due <= Date()))
      }.navigationTitle(tr("会话设置"))
      .toolbar { ToolbarItem(placement:.cancellationAction){ Button(tr("取消")){dismiss()} } }
      .onAppear {
        guard revision == 0 else { return }
        revision = initial["desk_revision"].int
        subject = initial["subject"].string
        progress = initial["progress"].string
        priority = initial["priority"].int
        if initial["due"].int > 0 { due = Date(timeIntervalSince1970:Double(initial["due"].int)) }
      }
    }
  }
}
#endif
