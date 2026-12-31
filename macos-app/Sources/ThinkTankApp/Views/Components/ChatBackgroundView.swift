import AppKit
import SwiftUI
import UniformTypeIdentifiers

struct ChatBackgroundLayerView: View {
    let config: ChatBackgroundConfig
    let imageProvider: (String?) -> NSImage?
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        ZStack {
            switch config.preset {
            case .systemDefault:
                Color.clear

            case .warmPaper:
                if colorScheme == .dark {
                    Color(red: 0.13, green: 0.12, blue: 0.105)
                } else {
                    Color(red: 0.985, green: 0.968, blue: 0.935)
                }

            case .mistBlue:
                if colorScheme == .dark {
                    Color(red: 0.085, green: 0.115, blue: 0.155)
                } else {
                    Color(red: 0.945, green: 0.968, blue: 0.995)
                }

            case .sageGreen:
                if colorScheme == .dark {
                    Color(red: 0.085, green: 0.125, blue: 0.105)
                } else {
                    Color(red: 0.945, green: 0.975, blue: 0.952)
                }

            case .lavenderHaze:
                if colorScheme == .dark {
                    Color(red: 0.115, green: 0.098, blue: 0.150)
                } else {
                    Color(red: 0.965, green: 0.950, blue: 0.992)
                }

            case .dotGrid:
                ZStack {
                    if colorScheme == .dark {
                        Color(red: 0.105, green: 0.110, blue: 0.120)
                    } else {
                        Color(red: 0.980, green: 0.982, blue: 0.988)
                    }
                    Canvas { context, size in
                        let step: CGFloat = 20
                        let dotColor = colorScheme == .dark
                            ? Color.white.opacity(0.085)
                            : Color.black.opacity(0.085)
                        // Build one combined path so the whole grid is filled in a single draw pass.
                        var dots = Path()
                        var y: CGFloat = 10
                        while y < size.height {
                            var x: CGFloat = 10
                            while x < size.width {
                                dots.addEllipse(in: CGRect(x: x - 0.85, y: y - 0.85, width: 1.7, height: 1.7))
                                x += step
                            }
                            y += step
                        }
                        context.fill(dots, with: .color(dotColor))
                    }
                }

            case .auroraGradient:
                ZStack {
                    LinearGradient(
                        colors: colorScheme == .dark
                            ? [
                                Color(red: 0.08, green: 0.11, blue: 0.18),
                                Color(red: 0.10, green: 0.14, blue: 0.16),
                                Color(red: 0.13, green: 0.10, blue: 0.18)
                            ]
                            : [
                                Color(red: 0.92, green: 0.96, blue: 1.00),
                                Color(red: 0.93, green: 0.98, blue: 0.96),
                                Color(red: 0.96, green: 0.93, blue: 1.00)
                            ],
                        startPoint: .topLeading,
                        endPoint: .bottomTrailing
                    )
                    RadialGradient(
                        colors: [
                            (colorScheme == .dark ? Color.teal : Color.blue).opacity(colorScheme == .dark ? 0.14 : 0.08),
                            Color.clear
                        ],
                        center: .topTrailing,
                        startRadius: 20,
                        endRadius: 420
                    )
                }

            case .customColor:
                let tint = ChatColorCodec.color(fromHex: config.customHexColor)
                let strength = min(max(config.overlayOpacity, 0.06), 0.72)
                ZStack {
                    Color(nsColor: .windowBackgroundColor)
                    tint.opacity(strength)
                }

            case .customImage:
                if let nsImage = imageProvider(config.customImageFileName) {
                    GeometryReader { geo in
                        Image(nsImage: nsImage)
                            .resizable()
                            .scaledToFill()
                            .frame(width: geo.size.width, height: geo.size.height)
                            .blur(radius: CGFloat(max(0, config.blurRadius)))
                            .clipped()
                    }
                    .overlay(
                        (colorScheme == .dark ? Color.black : Color.white)
                            .opacity(min(max(config.overlayOpacity, 0), 0.85))
                    )
                } else {
                    Color.clear
                }
            }
        }
        .animation(AppTheme.Motion.surfaceCrossfade(reduceMotion: reduceMotion), value: config)
        .allowsHitTesting(false)
    }
}

struct ChatBackgroundSwatchView: View {
    let preset: ChatBackgroundPreset
    let customHexColor: String?
    let customImage: NSImage?
    let isSelected: Bool
    let onSelect: () -> Void

    var body: some View {
        Button(action: onSelect) {
            ChatBackgroundSwatchContent(
                preset: preset,
                customHexColor: customHexColor,
                customImage: customImage,
                isSelected: isSelected
            )
        }
        .buttonStyle(
            InteractiveCardButtonStyle(
                tint: .accentColor,
                cornerRadius: AppTheme.Radius.md,
                isSelected: isSelected,
                hoverScale: 1.025,
                drawsChrome: false
            )
        )
    }
}

private struct ChatBackgroundSwatchContent: View {
    let preset: ChatBackgroundPreset
    let customHexColor: String?
    let customImage: NSImage?
    let isSelected: Bool

    @Environment(\.isCardHovered) private var isHovered
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        VStack(spacing: 6) {
            ZStack {
                ChatBackgroundLayerView(
                    config: ChatBackgroundConfig(
                        preset: preset,
                        customHexColor: customHexColor,
                        customImageFileName: nil,
                        overlayOpacity: preset == .customColor ? 0.22 : 0.35,
                        blurRadius: 0
                    ),
                    imageProvider: { _ in customImage }
                )
                .frame(height: 54)
                .background(Color(nsColor: .windowBackgroundColor))
                .clipShape(RoundedRectangle(cornerRadius: AppTheme.Radius.md))

                VStack(spacing: 4) {
                    HStack {
                        Spacer()
                        RoundedRectangle(cornerRadius: 4)
                            .fill(Color.accentColor.opacity(0.28))
                            .frame(width: 34, height: 8)
                    }
                    HStack {
                        RoundedRectangle(cornerRadius: 4)
                            .fill(Color.secondary.opacity(0.25))
                            .frame(width: 44, height: 8)
                        Spacer()
                    }
                }
                .padding(8)

                if isSelected {
                    VStack {
                        HStack {
                            Spacer()
                            Image(systemName: "checkmark.circle.fill")
                                .font(.caption)
                                .foregroundStyle(.white, Color.accentColor)
                                .padding(4)
                        }
                        Spacer()
                    }
                    .transition(reduceMotion ? .opacity : .scale(scale: 0.6).combined(with: .opacity))
                }
            }
            .overlay(
                RoundedRectangle(cornerRadius: AppTheme.Radius.md)
                    .strokeBorder(
                        isSelected
                            ? Color.accentColor
                            : (isHovered ? Color.accentColor.opacity(0.45) : AppTheme.subtleBorder),
                        lineWidth: isSelected ? 2 : 1
                    )
            )
            .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: isSelected)
            .animation(AppTheme.Motion.hover, value: isHovered)

            Text(preset.displayName)
                .font(.caption)
                .foregroundStyle(isSelected || isHovered ? .primary : .secondary)
                .lineLimit(1)
        }
        .padding(2)
    }
}

@MainActor
final class ChatBackgroundPickerUIState: ObservableObject {
    @Published var applyGlobally: Bool = false
    @Published var selectedColor: Color = Color.accentColor
    @Published var overlayOpacity: Double = 0.35
    @Published var blurRadius: Double = 0
    @Published var errorMessage: String?
}

struct ChatBackgroundPickerSheet: View {
    @ObservedObject var backgroundStore: ChatBackgroundStore
    let conversationID: String?
    let conversationTitle: String?
    let onClose: () -> Void

    @StateObject private var ui = ChatBackgroundPickerUIState()

    private var activeConfig: ChatBackgroundConfig {
        ui.applyGlobally
            ? backgroundStore.preferences.globalDefault
            : backgroundStore.effectiveBackground(for: conversationID)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text("自定义聊天背景")
                        .font(.title3.bold())
                    if let title = conversationTitle, !title.isEmpty {
                        Text("当前会话：\(title)")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
                Spacer()
                Button("完成", action: onClose)
                    .keyboardShortcut(.cancelAction)
                    .buttonStyle(InteractiveActionButtonStyle(variant: .primary, controlSize: .small))
            }

            if conversationID != nil {
                Picker("应用范围", selection: $ui.applyGlobally) {
                    Text("仅当前会话").tag(false)
                    Text("所有会话默认").tag(true)
                }
                .pickerStyle(.segmented)
                .onChange(of: ui.applyGlobally) { _, _ in
                    syncControlsFromActive()
                }
            }

            if let errorMessage = ui.errorMessage {
                InlineErrorBanner(message: errorMessage) {
                    ui.errorMessage = nil
                }
            }

            // Live mini chat preview
            ZStack {
                ChatBackgroundLayerView(
                    config: activeConfig,
                    imageProvider: { backgroundStore.image(for: $0) }
                )
                .background(Color(nsColor: .windowBackgroundColor))

                VStack(spacing: 8) {
                    HStack {
                        Spacer()
                        Text("帮我分析一下本次架构方案的优缺点")
                            .font(.caption)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 6)
                            .background(
                                activeConfig.usesFrostedBubbles ? AnyShapeStyle(.regularMaterial) : AnyShapeStyle(Color.accentColor.opacity(0.16)),
                                in: RoundedRectangle(cornerRadius: 10)
                            )
                            .overlay(
                                RoundedRectangle(cornerRadius: 10)
                                    .strokeBorder(Color.accentColor.opacity(0.28), lineWidth: 0.75)
                            )
                    }
                    HStack(alignment: .top, spacing: 6) {
                        Image(systemName: "brain.head.profile")
                            .font(.caption)
                            .foregroundStyle(.tint)
                            .frame(width: 22, height: 22)
                            .background(Color.accentColor.opacity(0.15), in: Circle())
                        Text("好的，我从性能、可扩展性与可维护性三个维度为你拆解…")
                            .font(.caption)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 6)
                            .background(
                                activeConfig.usesFrostedBubbles ? AnyShapeStyle(.regularMaterial) : AnyShapeStyle(AppTheme.subtleFill),
                                in: RoundedRectangle(cornerRadius: 10)
                            )
                            .overlay(
                                RoundedRectangle(cornerRadius: 10)
                                    .strokeBorder(AppTheme.subtleBorder, lineWidth: 0.75)
                            )
                        Spacer()
                    }
                }
                .padding(14)
            }
            .frame(height: 112)
            .clipShape(RoundedRectangle(cornerRadius: AppTheme.Radius.lg))
            .overlay(
                RoundedRectangle(cornerRadius: AppTheme.Radius.lg)
                    .strokeBorder(AppTheme.subtleBorder, lineWidth: 1)
            )

            // Built-in presets grid
            VStack(alignment: .leading, spacing: 8) {
                Text("推荐预设")
                    .font(.caption.bold())
                    .foregroundStyle(.secondary)

                LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 10), count: 4), spacing: 10) {
                    ForEach(ChatBackgroundPreset.builtInPresets) { preset in
                        ChatBackgroundSwatchView(
                            preset: preset,
                            customHexColor: nil,
                            customImage: nil,
                            isSelected: activeConfig.preset == preset
                        ) {
                            backgroundStore.setPreset(preset, for: conversationID, applyGlobally: ui.applyGlobally)
                            syncControlsFromActive()
                        }
                    }
                }
            }

            Divider()

            // Custom Color & Custom Image
            VStack(alignment: .leading, spacing: 10) {
                HStack(spacing: 12) {
                    ColorPicker("自定义纯色", selection: $ui.selectedColor, supportsOpacity: false)
                        .onChange(of: ui.selectedColor) { _, newColor in
                            let hex = ChatColorCodec.hexString(from: newColor)
                            let strength = activeConfig.preset == .customColor ? ui.overlayOpacity : 0.16
                            let cfg = ChatBackgroundConfig(
                                preset: .customColor,
                                customHexColor: hex,
                                customImageFileName: activeConfig.customImageFileName,
                                overlayOpacity: strength,
                                blurRadius: 0
                            )
                            ui.overlayOpacity = strength
                            backgroundStore.setBackground(cfg, for: conversationID, applyGlobally: ui.applyGlobally)
                        }

                    Spacer()

                    Button {
                        pickCustomImage()
                    } label: {
                        Label(
                            activeConfig.preset == .customImage ? "更换背景图片…" : "选择本地图片…",
                            systemImage: "photo.on.rectangle.angled"
                        )
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .secondary, controlSize: .small))
                }

                if activeConfig.preset == .customColor {
                    HStack(spacing: 10) {
                        Text("色彩浓度")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .frame(width: 64, alignment: .leading)
                        Slider(value: $ui.overlayOpacity, in: 0.06...0.55) { _ in }
                            .onChange(of: ui.overlayOpacity) { _, val in
                                var cfg = activeConfig
                                cfg.overlayOpacity = val
                                backgroundStore.updateBackgroundTransient(cfg, for: conversationID, applyGlobally: ui.applyGlobally)
                            }
                        Text("\(Int(ui.overlayOpacity * 100))%")
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(.secondary)
                            .frame(width: 36, alignment: .trailing)
                    }
                }

                if activeConfig.preset == .customImage {
                    HStack(spacing: 10) {
                        Text("护眼遮罩")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .frame(width: 64, alignment: .leading)
                        Slider(value: $ui.overlayOpacity, in: 0.0...0.82)
                            .onChange(of: ui.overlayOpacity) { _, val in
                                var cfg = activeConfig
                                cfg.overlayOpacity = val
                                backgroundStore.updateBackgroundTransient(cfg, for: conversationID, applyGlobally: ui.applyGlobally)
                            }
                        Text("\(Int(ui.overlayOpacity * 100))%")
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(.secondary)
                            .frame(width: 36, alignment: .trailing)
                    }

                    HStack(spacing: 10) {
                        Text("背景模糊")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .frame(width: 64, alignment: .leading)
                        Slider(value: $ui.blurRadius, in: 0.0...18.0)
                            .onChange(of: ui.blurRadius) { _, val in
                                var cfg = activeConfig
                                cfg.blurRadius = val
                                backgroundStore.updateBackgroundTransient(cfg, for: conversationID, applyGlobally: ui.applyGlobally)
                            }
                        Text("\(Int(ui.blurRadius))pt")
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(.secondary)
                            .frame(width: 36, alignment: .trailing)
                    }
                }
            }

            Divider()

            HStack {
                if activeConfig.isCustomSurface || backgroundStore.hasConversationOverride(for: conversationID) {
                    Button(role: .destructive) {
                        backgroundStore.resetBackground(for: conversationID, resetGlobal: ui.applyGlobally)
                        syncControlsFromActive()
                    } label: {
                        Label(
                            ui.applyGlobally ? "恢复全局默认" : (backgroundStore.hasConversationOverride(for: conversationID) ? "恢复跟随全局" : "恢复默认背景"),
                            systemImage: "arrow.counterclockwise"
                        )
                    }
                    .buttonStyle(InteractiveActionButtonStyle(variant: .destructiveSecondary, controlSize: .small))
                }

                Spacer()

                Text("提示：随时可在聊天框内右键快速切换背景")
                    .font(.caption2)
                    .foregroundStyle(.tertiary)
            }
        }
        .padding(20)
        .frame(width: 520)
        .onAppear {
            if conversationID == nil {
                ui.applyGlobally = true
            }
            syncControlsFromActive()
        }
    }

    private func syncControlsFromActive() {
        let cfg = activeConfig
        if let hex = cfg.customHexColor {
            ui.selectedColor = ChatColorCodec.color(fromHex: hex)
        }
        ui.overlayOpacity = cfg.overlayOpacity
        ui.blurRadius = cfg.blurRadius
    }

    private func pickCustomImage() {
        let panel = NSOpenPanel()
        panel.title = "选择聊天背景图片"
        panel.prompt = "设为背景"
        panel.allowsMultipleSelection = false
        panel.canChooseDirectories = false
        panel.allowedContentTypes = [.image, .png, .jpeg, .webP, .heic]
        if panel.runModal() == .OK, let url = panel.url {
            do {
                let updated = try backgroundStore.applyCustomImage(from: url, for: conversationID, applyGlobally: ui.applyGlobally)
                ui.overlayOpacity = updated.overlayOpacity
                ui.blurRadius = updated.blurRadius
                ui.errorMessage = nil
            } catch {
                ui.errorMessage = error.localizedDescription
            }
        }
    }
}
