import SwiftUI

/// Helper that builds an `AttributedString` highlighting all whitespace-separated query tokens
/// (case-insensitive) with a warm yellow background for search visibility.
enum SearchTextHighlighter {
    static func highlightedAttributedString(
        _ text: String,
        query: String,
        highlightColor: Color = Color.yellow.opacity(0.45)
    ) -> AttributedString {
        var attributed = AttributedString(text)
        let tokens = query
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .split(whereSeparator: { $0.isWhitespace })
            .map(String.init)
            .filter { !$0.isEmpty }
        guard !tokens.isEmpty else { return attributed }

        for token in tokens {
            var searchStart = attributed.startIndex
            while searchStart < attributed.endIndex,
                  let range = attributed[searchStart..<attributed.endIndex].range(
                      of: token,
                      options: [.caseInsensitive, .diacriticInsensitive]
                  ) {
                attributed[range].backgroundColor = highlightColor
                attributed[range].foregroundColor = .primary
                searchStart = range.upperBound
            }
        }
        return attributed
    }

    static func formattedTimestamp(_ isoString: String) -> String {
        let iso = ISO8601DateFormatter()
        iso.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        var date = iso.date(from: isoString)
        if date == nil {
            iso.formatOptions = [.withInternetDateTime]
            date = iso.date(from: isoString)
        }
        guard let date else { return isoString }
        let df = DateFormatter()
        df.dateFormat = Calendar.current.isDateInToday(date) ? "HH:mm" : "MM-dd HH:mm"
        return df.string(from: date)
    }
}

/// Compact search bar displayed at the top of `ChatView` when searching within the current conversation (⌘F).
struct InChatSearchBar: View {
    @ObservedObject var vm: ThinkTankViewModel
    @FocusState private var isFieldFocused: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var hasQuery: Bool {
        !vm.inChatSearchQuery.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    private var counterText: String {
        if !hasQuery { return "" }
        if vm.isInChatSearching { return "" }
        if vm.inChatSearchHits.isEmpty { return "无匹配" }
        return "\(vm.currentInChatMatchIndex + 1) / \(vm.inChatSearchTotal)"
    }

    var body: some View {
        HStack(spacing: 8) {
            HStack(spacing: 6) {
                Image(systemName: "magnifyingglass")
                    .foregroundStyle(isFieldFocused ? Color.accentColor : Color.secondary)
                    .font(.caption)
                    .accessibilityHidden(true)

                TextField("在当前会话中搜索历史消息…", text: Binding(
                    get: { vm.inChatSearchQuery },
                    set: { vm.scheduleInChatSearch($0) }
                ))
                .textFieldStyle(.plain)
                .font(.subheadline)
                .focused($isFieldFocused)
                .onSubmit {
                    if vm.inChatSearchHits.isEmpty {
                        vm.scheduleInChatSearch(vm.inChatSearchQuery, immediate: true)
                    } else {
                        vm.navigateInChatMatch(delta: 1)
                    }
                }
                .onExitCommand {
                    vm.closeInChatSearch(clearHighlight: true)
                }

                if vm.isInChatSearching {
                    RotatingArcSpinner(size: 12, lineWidth: 1.6, tint: .secondary)
                        .transition(.opacity)
                } else if !vm.inChatSearchQuery.isEmpty {
                    Button {
                        vm.scheduleInChatSearch("")
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                            .font(.caption)
                    }
                    .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary, size: 24))
                    .accessibilityLabel("清空会话内搜索词")
                    .help("清空搜索词")
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 3)
            .frame(minHeight: 28)
            .background(Color(nsColor: .textBackgroundColor), in: RoundedRectangle(cornerRadius: AppTheme.Radius.sm))
            .overlay(
                RoundedRectangle(cornerRadius: AppTheme.Radius.sm)
                    .strokeBorder(
                        isFieldFocused ? Color.accentColor.opacity(0.62) : AppTheme.subtleBorder,
                        lineWidth: isFieldFocused ? 1.25 : 1
                    )
            )
            .shadow(color: isFieldFocused ? Color.accentColor.opacity(0.12) : .clear, radius: 2.5)
            .animation(.easeOut(duration: 0.14), value: isFieldFocused)
            .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: vm.isInChatSearching)
            .frame(maxWidth: 340)

            if hasQuery {
                Group {
                    if vm.isInChatSearching {
                        Text("搜索中…")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    } else if !counterText.isEmpty {
                        Text(counterText)
                            .font(.caption.monospacedDigit())
                            .contentTransition(.numericText())
                            .foregroundStyle(vm.inChatSearchHits.isEmpty ? .orange : .secondary)
                    }
                }
                .frame(minWidth: 58, alignment: .center)
                .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: counterText)
            }

            HStack(spacing: 4) {
                Button {
                    vm.navigateInChatMatch(delta: -1)
                } label: {
                    Image(systemName: "chevron.up")
                        .font(.caption.weight(.semibold))
                }
                .buttonStyle(InteractiveIconCircleButtonStyle(tint: .primary, size: 24))
                .disabled(vm.inChatSearchHits.isEmpty)
                .accessibilityLabel("上一条匹配消息")
                .help("上一条匹配")

                Button {
                    vm.navigateInChatMatch(delta: 1)
                } label: {
                    Image(systemName: "chevron.down")
                        .font(.caption.weight(.semibold))
                }
                .buttonStyle(InteractiveIconCircleButtonStyle(tint: .primary, size: 24))
                .disabled(vm.inChatSearchHits.isEmpty)
                .accessibilityLabel("下一条匹配消息")
                .help("下一条匹配")
            }

            Spacer()

            Button {
                vm.openGlobalSearch()
            } label: {
                Label("全局搜索", systemImage: "globe")
                    .font(.caption)
            }
            .buttonStyle(InteractiveGhostButtonStyle(tint: .accentColor, horizontalPadding: 8, verticalPadding: 4))
            .help("跨所有历史会话搜索 (⌘K)")

            Button {
                vm.closeInChatSearch(clearHighlight: true)
            } label: {
                Image(systemName: "xmark")
                    .font(.caption.weight(.semibold))
            }
            .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary, size: 24))
            .keyboardShortcut(.escape, modifiers: [])
            .accessibilityLabel("关闭会话内搜索")
            .help("关闭会话内搜索 (Esc)")
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 6)
        .background(Color(nsColor: .controlBackgroundColor).opacity(0.85))
        .onAppear {
            isFieldFocused = true
        }
        .onChange(of: vm.showInChatSearch) { _, shown in
            if shown {
                isFieldFocused = true
            }
        }
    }
}

/// Modal sheet for searching across all conversations and jumping directly to the matched message (⌘K).
struct GlobalMessageSearchSheet: View {
    @ObservedObject var vm: ThinkTankViewModel
    @FocusState private var isFieldFocused: Bool

    var body: some View {
        VStack(spacing: 0) {
            // Search Header
            HStack(spacing: 10) {
                Image(systemName: "magnifyingglass")
                    .font(.title3)
                    .foregroundStyle(.secondary)
                    .accessibilityHidden(true)

                TextField("搜索全部历史会话内容（支持多关键词、附件名）…", text: Binding(
                    get: { vm.globalSearchQuery },
                    set: { vm.scheduleGlobalSearch($0) }
                ))
                .textFieldStyle(.plain)
                .font(.title3)
                .focused($isFieldFocused)
                .onSubmit {
                    if let first = vm.globalSearchResults.first {
                        vm.jumpToSearchHit(first, query: vm.globalSearchQuery)
                    } else {
                        vm.scheduleGlobalSearch(vm.globalSearchQuery, immediate: true)
                    }
                }

                if vm.isGlobalSearching {
                    RotatingArcSpinner(size: 15, lineWidth: 1.8, tint: .accentColor)
                } else if !vm.globalSearchQuery.isEmpty {
                    Button {
                        vm.scheduleGlobalSearch("")
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                    }
                    .buttonStyle(InteractiveIconCircleButtonStyle(tint: .secondary))
                    .accessibilityLabel("清空全局搜索词")
                    .help("清空搜索词")
                }

                Button("关闭") {
                    vm.closeGlobalSearch()
                }
                .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                .keyboardShortcut(.cancelAction)
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 12)

            if let err = vm.sheetErrorMessage {
                InlineErrorBanner(message: err) {
                    vm.sheetErrorMessage = nil
                }
                .padding(.horizontal, 16)
                .padding(.bottom, 10)
            }

            Divider()

            // Result List / States
            let trimmed = vm.globalSearchQuery.trimmingCharacters(in: .whitespacesAndNewlines)
            if trimmed.isEmpty {
                VStack(spacing: 10) {
                    Image(systemName: "text.magnifyingglass")
                        .font(.system(size: 36))
                        .foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                    Text("输入关键词搜索全部历史消息")
                        .font(.headline)
                    Text("支持跨私聊与群聊检索；点击结果后会自动切换到对应会话并滚动定位到该条消息。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                        .frame(maxWidth: 380)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if vm.globalSearchResults.isEmpty && !vm.isGlobalSearching {
                VStack(spacing: 8) {
                    Image(systemName: "magnifyingglass")
                        .font(.system(size: 32))
                        .foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                    Text("未找到包含「\(trimmed)」的历史消息")
                        .font(.headline)
                    Text("尝试缩短关键词或用空格分隔多个词进行匹配")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                VStack(spacing: 0) {
                    HStack {
                        Text("共找到 \(vm.globalSearchTotal) 条匹配消息" + (vm.globalSearchTotal > vm.globalSearchResults.count ? "（显示最新 \(vm.globalSearchResults.count) 条）" : ""))
                            .font(.caption.monospacedDigit())
                            .contentTransition(.numericText())
                            .foregroundStyle(.secondary)
                        Spacer()
                        Text("点击条目跳转定位")
                            .font(.caption)
                            .foregroundStyle(.tertiary)
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 6)
                    .background(Color.secondary.opacity(0.05))

                    Divider()

                    List(vm.globalSearchResults) { hit in
                        Button {
                            vm.jumpToSearchHit(hit, query: vm.globalSearchQuery)
                        } label: {
                            GlobalSearchHitRow(
                                hit: hit,
                                query: vm.globalSearchQuery,
                                senderName: hit.senderType == "user" ? "我" : vm.agentName(for: hit.senderAgentID)
                            )
                        }
                        .buttonStyle(
                            InteractiveCardButtonStyle(
                                tint: .accentColor,
                                cornerRadius: AppTheme.Radius.md,
                                drawsChrome: false
                            )
                        )
                        .listRowInsets(EdgeInsets(top: 3, leading: 10, bottom: 3, trailing: 10))
                    }
                    .listStyle(.inset)
                }
            }
        }
        .frame(width: 640, height: 480)
        .onAppear {
            isFieldFocused = true
        }
    }
}

private struct GlobalSearchHitRow: View {
    let hit: MessageSearchHitModel
    let query: String
    let senderName: String

    @Environment(\.isCardHovered) private var isHovered
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 6) {
                Image(systemName: hit.conversationType == "group" ? "person.3.fill" : "bubble.left.and.bubble.right.fill")
                    .font(.caption)
                    .foregroundStyle(.tint)
                    .accessibilityHidden(true)

                Text(hit.conversationTitle)
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(.primary)
                    .lineLimit(1)

                Text("·")
                    .foregroundStyle(.tertiary)

                Text(senderName)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)

                Spacer()

                Text(SearchTextHighlighter.formattedTimestamp(hit.createdAt))
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(.secondary)

                Image(systemName: "return")
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(Color.accentColor)
                    .opacity(isHovered ? 1 : 0)
                    .offset(x: (!reduceMotion && isHovered) ? 0 : -3)
                    .animation(AppTheme.Motion.hover, value: isHovered)
                    .accessibilityHidden(true)
            }

            Text(SearchTextHighlighter.highlightedAttributedString(hit.snippet, query: query))
                .font(.callout)
                .foregroundStyle(.primary)
                .lineLimit(3)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 6)
        .contentShape(Rectangle())
    }
}
