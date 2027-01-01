import SwiftUI

#if os(macOS)
  import AppKit
#elseif os(iOS)
  import UIKit
#endif

struct Referral: View {
  @EnvironmentObject private var model: Member
  @State private var explanation = false

  private var link: URL? {
    guard let url = URL(string: model.snapshot["invite_url"].string),
      url.scheme == "https", url.host != nil
    else { return nil }
    return url
  }

  @ViewBuilder private func sharingButtons<Content: View>(@ViewBuilder _ content: () -> Content)
    -> some View
  {
    FCButtonGroup(content: content)
  }

  @ViewBuilder private func sharing(_ code: String) -> some View {
    #if os(tvOS)
      if let link, let image = paymentImage(link) {
        VStack(spacing: 10) {
          Image(decorative: image, scale: 1).interpolation(.none).resizable()
            .frame(width: 185, height: 185).padding(26)
            .background(Color.white, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
          Text(tr("扫码分享邀请链接")).font(.footnote).foregroundStyle(.secondary)
        }
      }
    #else
      sharingButtons {
        Button {
          model.feedback.copy(code, confirmation: FCInteraction.code)
        } label: {
          Label(tr("复制邀请码"), systemImage: "doc.on.doc")
        }
        .fcAction(.secondary, size: .medium, fullWidth: true).disabled(code.isEmpty)
        if let link {
          if #available(iOS 16, macOS 13, *) {
            ShareLink(item: link) { Label(tr("分享邀请链接"), systemImage: "square.and.arrow.up") }
              .fcAction(.secondary, size: .medium, fullWidth: true)
          } else {
            Button(tr("复制邀请链接")) { model.feedback.copy(link.absoluteString, confirmation: FCInteraction.link) }.fcAction(.secondary, size: .medium, fullWidth: true)
          }
        }
      }
    #endif
  }

  var body: some View {
    let w = model.wallet
    Block {
      if w["invite_disabled"].flag || w["invite_code"].string.isEmpty {
        Text(tr("邀请已暂停")).foregroundStyle(.secondary)
      } else {
        let code = w["invite_code"].string
        let label = VStack(alignment: .leading, spacing: 4) {
          Text(tr("我的邀请码")).foregroundStyle(.secondary)
          Text(verbatim: code).font(.title.bold()).fixedSize(horizontal: false, vertical: true)
        }
        #if os(tvOS)
          HStack(spacing: FCLayout.gap) {
            label
            Spacer(minLength: 0)
            sharing(code)
          }
        #else
          label
          sharing(code)
        #endif
      }
      DetailRow(tr("已邀请"), value: tr("{0} 人", w["invited"].int))
      HStack {
        Button {
          explanation = true
        } label: {
          HStack {
            Text(tr("有效邀请"))
            Image(systemName: "questionmark.circle").foregroundStyle(.tint)
          }
        }
        #if !os(tvOS)
          .buttonStyle(.plain)
        #endif
        Spacer()
        Text(tr("{0} 人", w["valid"].int))
      }.alert(tr("有效邀请"), isPresented: $explanation) {
        Button(tr("好"), role: .cancel) {}
      } message: {
        Text(tr("受邀人首次完成金额大于零的套餐订单后计为有效，每人只计一次。实际返佣请查看佣金明细。"))
      }
      DetailRow(tr("返佣比例"), value: "\(Double(w["referral_bp"].int)/100)%")
    }
    Block {
      VStack(alignment: .leading, spacing: 4) {
        Text(tr("可用佣金")).foregroundStyle(.secondary)
        Text(w["commission"].price).font(.title2.bold())
      }
      ReferralTerms(wallet: w)
      FCButtonGroup { commissionActions(w) }.disabled(w["commission"].int <= 0)
    }
    Block(menu: true) {
      Action(title: tr("邀请奖励"), icon: "gift") { model.sheet = .rewards }
      Action(title: tr("邀请记录"), icon: "person.2") { model.sheet = .inviteHistory }
      Action(title: tr("佣金明细"), icon: "list.bullet") { model.sheet = .commission }
      Action(title: tr("提现记录"), icon: "tray.and.arrow.up") { model.sheet = .withdrawals }
    }
  }

  @ViewBuilder private func commissionActions(_ wallet: Value) -> some View {
    let canTransfer = !wallet["invitation"]["no_transfer"].flag
    if canTransfer {
      Button(tr("划转到钱包")) { model.sheet = .transfer }.clientPrimaryAction()
    }
    if !wallet["invitation"]["no_withdrawal"].flag {
      Button(tr("申请提现")) { model.sheet = .withdraw }
        .fcAction(canTransfer ? .secondary : .primary)
        .disabled(wallet["commission"].int < wallet["invitation"]["min_withdrawal"].int)
    }
  }
}

struct InviteHistory: View {
  @EnvironmentObject private var model: Member
  @State private var index = 1
  @State private var rows: [Value] = []
  @State private var loading = true
  @State private var failed = false
  @State private var more = false

  private func load() async {
    loading = true
    failed = false
    do {
      let page = try await model.api.call("invites", ["page": .number(index)])
      try Task.checkCancellation()
      rows = page["items"].items
      more = page["more"].flag
    } catch {
      if Task.isCancelled { return }
      failed = true
      model.handle(error)
    }
    loading = false
  }

  var body: some View {
    ToolForm {
      if loading {
        ProgressView().frame(maxWidth: .infinity)
      } else if failed {
        Button(tr("重试")) { Task { await load() } }.fcAction(.secondary, size: .small)
      } else {
        if rows.isEmpty { Text(tr("暂无记录")).foregroundStyle(.secondary) }
        ForEach(Array(rows.enumerated()), id: \.offset) { offset, item in
          #if !os(iOS)
            if offset > 0 { Divider() }
          #endif
          HStack(spacing: 14) {
            VStack(alignment: .leading, spacing: 5) {
              Text(item["closed"].flag ? tr("已注销用户") : item["email"].string)
              if item["registered"].int > 0 {
                Text(item["registered"].date).font(.footnote).foregroundStyle(.secondary)
              }
            }
            Spacer()
            Text(item["valid"].flag ? tr("有效邀请") : tr("待首购"))
              .foregroundStyle(item["valid"].flag ? Color.green : Color.orange)
              .font(.subheadline)
          }
          .accessibilityElement(children: .combine)
          #if os(tvOS)
            .tvReadingFocus()
          #endif
        }
        if index > 1 || more {
          HStack {
            if index > 1 { Button(tr("上一页")) { index -= 1 } }
            Spacer()
            if more { Button(tr("下一页")) { index += 1 } }
          }
          .fcAction(.neutral, size: .small)
        }
      }
    }.task(id: index) { await load() }
  }
}
