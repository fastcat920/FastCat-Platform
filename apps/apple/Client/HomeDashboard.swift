import SwiftUI

#if os(iOS)
  import UIKit

  struct FCRootEdges: ViewModifier {
    @ViewBuilder func body(content: Content) -> some View {
      if #available(iOS 26, *) {
        content.scrollEdgeEffectStyle(.soft, for: [.top, .bottom])
      } else {
        content
      }
    }
  }

  struct HomeBackground: ViewModifier {
    @ViewBuilder func body(content: Content) -> some View {
      let background = Color(uiColor: .systemGroupedBackground).ignoresSafeArea()
      if #available(iOS 26, *) {
        // Native bars track the actual list edge and remain clear at rest.
        content.scrollContentBackground(.hidden)
          .background { background }
          .toolbarBackground(.automatic, for: .navigationBar, .tabBar)
      } else if #available(iOS 16, *) {
        content.scrollContentBackground(.hidden)
          .background { background }
          .toolbarBackground(.hidden, for: .navigationBar, .tabBar)
      } else {
        content.background { background }
      }
    }
  }

#endif

#if os(iOS) || os(macOS)
  enum HomeStyle {
    static let powerScale: CGFloat = 0.9
    static func powerDiameter(compact: Bool) -> CGFloat {
      (compact ? 158 : 186) * powerScale
    }
    #if os(macOS)
      static let detail = Font.system(size: 13)
      static let heading = Font.system(size: 15, weight: .bold)
    #else
      static let detail = Font.footnote
      static let heading = Font.subheadline.bold()
    #endif
    static let pageGap: CGFloat = 16
    static let slide = Animation.timingCurve(0.215, 0.61, 0.355, 1, duration: 0.32)
  }

  #if os(iOS)
  struct HomeDashboard<Information: View>: View {
    @EnvironmentObject private var model: Member
    @Environment(\.dynamicTypeSize) private var typeSize
    @ScaledMetric(relativeTo: .subheadline) private var statusHeight: CGFloat = 20
    let availableHeight: CGFloat
    let centerY: CGFloat
    @ViewBuilder let information: () -> Information

    var body: some View {
      // Budget for both cards even when every announcement has been read.
      // Keep the power control anchored while the membership overlay changes.
      let topSpace = centerY - FCLayout.info - 20 - 12
      let controls = FCLayout.node + FCDesignTokens.touch + 4 * 12
      let bottomSpace = availableHeight - centerY - controls - statusHeight * (model.local ? 2 : 1)
      let compact = typeSize >= .xxLarge ||
        min(topSpace, bottomSpace) < HomeStyle.powerDiameter(compact: false) / 2
      let diameter = HomeStyle.powerDiameter(compact: compact)
      let upper = max(0, centerY - diameter / 2)
      VStack(spacing: 0) {
        // Let unusually tall content grow into the scrollable row instead of clipping it.
        VStack(spacing: 0) {
          information()
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, 16).padding(.vertical, 10)
            .frame(minHeight: FCLayout.info)
            .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 26))
            .padding(.top, 20)
          Spacer(minLength: 12)
        }
        .frame(minHeight: upper)
        ConnectionButton(compact: compact)
        VStack(spacing: 0) {
          Text(model.startingConnection ? tr("未连接") : model.connectionTitle).font(HomeStyle.heading)
            .foregroundStyle(model.connected && !model.recovering ? Color.green : Color.primary)
            .padding(.top, 12)
          if model.local {
            Text(tr("本地演练 · 仅访问测试服务")).font(.footnote).foregroundStyle(.secondary)
          }
          Spacer(minLength: 12)
          FCSegmentedPicker(
            label: tr("分流方式"),
            options: [("rule", tr("智能分流")), ("global", tr("全局代理"))],
            selection: Binding(
              get: { model.routingMode },
              set: { next in
                guard next != model.routingMode else { return }
                Feedback.select()
                Task { await model.setRoutingMode(next) }
              })
          )
          .disabled(model.changingMode || model.connecting)
          .frame(maxWidth: typeSize >= .xxLarge ? .infinity : 260)
          Spacer(minLength: 12)
          HomeRouteButton()
            .padding(.horizontal, 16).padding(.vertical, 6)
            .frame(minHeight: FCLayout.node)
            .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 24))
          Spacer(minLength: 12)
        }
        .frame(minHeight: max(0, availableHeight - upper - diameter))
      }
      .frame(maxWidth: .infinity)
    }
  }

  #endif

#endif

struct HomeRouteButton: View {
  #if os(tvOS)
    private let iconSide: CGFloat = 60
  #else
    private let iconSide: CGFloat = 36
  #endif
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  private var name: String {
    model.connected && !model.actualName.isEmpty ? model.actualName : model.chosen
  }
  @EnvironmentObject private var model: Member

  var body: some View {
    Button {
      model.sheet = .lines
    } label: {
      HStack(spacing: 12) {
        Image(systemName: "globe").font(.title3).foregroundStyle(.tint)
          .frame(width: iconSide, height: iconSide).background(Color.fast.opacity(0.09), in: Circle())
          .accessibilityHidden(true)
        VStack(alignment: .leading, spacing: 1) {
          Text(tr("节点选择")).font(.caption)
          Text(model.network["lines"].items.isEmpty && !model.connected ? tr("暂无可用节点") : name).id(name)
            .font(.subheadline.weight(.semibold)).foregroundStyle(.tint).fixedSize(horizontal: false, vertical: true)
        }
        Spacer(minLength: 0)
        let id = model.connected ? model.actualID : model.selected
        if !id.isEmpty, model.homeSampleVersion == model.network["version"].string,
           let sample = model.homeSamples[id] {
          RouteDelay(sample: sample, measuring: false, icon: model.remote["features"]["latency"].string == "icon")
            .font(.caption.bold()).padding(.vertical, 5).padding(.horizontal, 7)
            .background(Color.secondary.opacity(0.08), in: Capsule())
        }
        Image(systemName: "chevron.forward").font(.body.weight(.semibold))
          .foregroundStyle(.secondary).accessibilityHidden(true)
      }.frame(minHeight: 44).contentShape(Rectangle())
        .animation(reduceMotion ? nil : .easeOut(duration: 0.15), value: name)
    }
    #if os(tvOS)
      .buttonStyle(.bordered).buttonBorderShape(.roundedRectangle(radius: 22))
    #else
      .buttonStyle(.plain)
    #endif
    .disabled(model.connecting)
  }
}

#if os(iOS) || os(macOS)
  #if os(iOS)
  // On older systems the page can move with the finger. Exclude drags
  // explicitly so cancelling a page turn does not activate the card.
  private struct BulletinTap: PrimitiveButtonStyle {
    @ViewBuilder func makeBody(configuration: Configuration) -> some View {
      if #available(iOS 18, *) {
        Button(configuration).buttonStyle(.plain)
      } else {
        configuration.label
          .contentShape(Rectangle())
          .simultaneousGesture(
            DragGesture(minimumDistance: 18, coordinateSpace: .global)
              .exclusively(before: TapGesture())
              .onEnded { gesture in
                if case .second = gesture { configuration.trigger() }
              }
          )
          .accessibilityAddTraits(.isButton)
          .accessibilityAction { configuration.trigger() }
      }
    }
  }

  #endif

  // Animate in page widths so rotation and compact layouts use the same slide.
  struct BulletinOffset: GeometryEffect {
    var animatableData: CGFloat
    func effectValue(size: CGSize) -> ProjectionTransform {
      ProjectionTransform(CGAffineTransform(translationX: animatableData * (size.width + HomeStyle.pageGap), y: 0))
    }
  }

  struct BulletinPages: View, Animatable {
    let count: Int
    let current: Int
    var progress: CGFloat
    let advance: (Int) -> Void

    nonisolated var animatableData: CGFloat {
      get { progress }
      set { progress = newValue }
    }

    var body: some View {
      HStack(spacing: 6) {
        ForEach(0..<count, id: \.self) { page in
          let weight = BulletinMotion.weight(page: page, count: count, progress: progress)
          let dot = Capsule().fill(Color.secondary.opacity(0.28))
            .overlay { Capsule().fill(Color.accentColor).opacity(weight) }
            .frame(width: 6 + 12 * weight, height: 6)
          #if os(macOS)
            Button { advance(page - current) } label: {
              dot.frame(height: 20).padding(.horizontal, 3).contentShape(Rectangle())
            }.buttonStyle(.plain).accessibilityLabel("\(page + 1)/\(count)")
              .accessibilityAddTraits(page == current ? .isSelected : [])
          #else
            dot
          #endif
        }
      }
      .frame(maxWidth: .infinity)
      #if os(macOS)
      .accessibilityElement(children: .contain)
      #else
      .accessibilityElement(children: .ignore)
      #endif
      .accessibilityIdentifier("home.pages")
      .accessibilityLabel(tr("公告"))
      .accessibilityValue("\(current + 1)/\(count)")
      .accessibilityAdjustableAction { direction in
        switch direction {
        case .increment: advance(1)
        case .decrement: advance(-1)
        @unknown default: break
        }
      }
    }
  }

  struct HomeBulletin: View {
    @EnvironmentObject private var model: Member
    @Environment(\.dynamicTypeSize) private var size
    let news: Value
    let preview: String

    private func heading(compact: Bool) -> some View {
      let tint: Color = news["level"].string == "urgent" ? .red : .accentColor
      return HStack(spacing: 8) {
        Button { model.openAnnouncement(news.id) } label: {
          HStack(spacing: 8) {
            Image(systemName: "megaphone").font(.footnote.weight(.medium))
              .foregroundStyle(tint).frame(width: 24, height: 24)
              .background(tint.opacity(0.12), in: Circle())
              .overlay(alignment: .topTrailing) {
                if news["seen"].int == 0 {
                  Circle().fill(.red).frame(width: 8, height: 8)
                }
              }.accessibilityHidden(true)
            Text(news.localized("title")).font(HomeStyle.heading)
              .lineLimit(compact ? 2 : 1)
              .fixedSize(horizontal: !compact, vertical: true)
              .frame(maxWidth: .infinity, alignment: .leading)
          }.frame(minHeight: 44).contentShape(Rectangle())
        }.accessibilityValue(news["seen"].int == 0 ? tr("未读") : "")
        Button {
          model.inboxTab = .announcements
          model.sheet = .notices
        } label: {
          HStack(spacing: 4) {
            if !compact && news["starts"].int > 0 {
              Text(news["starts"].date).fixedSize()
            }
            Image(systemName: "chevron.forward")
          }.font(.caption.weight(.semibold)).foregroundStyle(.secondary)
            .frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
        }.accessibilityLabel(tr("全部公告"))
          .accessibilityValue(news["starts"].int > 0 ? news["starts"].date : "")
      }
    }

    var body: some View {
      VStack(alignment: .leading, spacing: 4) {
        if #available(iOS 16, macOS 13, *) {
          ViewThatFits(in: .horizontal) {
            heading(compact: false)
            heading(compact: true)
          }
        } else {
          heading(compact: size >= .xxLarge || InterfaceLanguage.usesEnglish)
        }
        Button { model.openAnnouncement(news.id) } label: {
          Text(preview).font(HomeStyle.detail).foregroundStyle(.secondary).lineSpacing(3)
            .lineLimit(3)
            .fixedSize(horizontal: false, vertical: true)
            .frame(maxWidth: .infinity, minHeight: 44, alignment: .topLeading)
            .contentShape(Rectangle())
        }.accessibilityHint(tr("查看公告"))
      }.multilineTextAlignment(.leading)
        #if os(iOS)
          .buttonStyle(BulletinTap())
        #else
          .buttonStyle(.plain)
        #endif
    }
  }

#endif
