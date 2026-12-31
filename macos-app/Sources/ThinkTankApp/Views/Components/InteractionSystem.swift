import AppKit
import SwiftUI

// MARK: - Unified Motion & Interaction Tokens

extension AppTheme {
    enum Motion {
        static let hover: Animation = .easeOut(duration: 0.12)
        static let pressDown: Animation = .easeOut(duration: 0.09)
        static let spinnerRotation: Animation = .linear(duration: 0.85).repeatForever(autoreverses: false)
        static let spinnerPulse: Animation = .easeInOut(duration: 1.1).repeatForever(autoreverses: true)

        static func press(isPressed: Bool, reduceMotion: Bool) -> Animation {
            if reduceMotion {
                return .easeOut(duration: 0.08)
            }
            return isPressed ? pressDown : .snappy(duration: 0.18, extraBounce: 0)
        }

        static func state(reduceMotion: Bool) -> Animation {
            reduceMotion ? .linear(duration: 0.12) : .smooth(duration: 0.18)
        }

        static func overlayIn(reduceMotion: Bool) -> Animation {
            reduceMotion ? .easeOut(duration: 0.14) : .spring(response: 0.24, dampingFraction: 0.88)
        }

        static func overlayOut(reduceMotion: Bool) -> Animation {
            reduceMotion ? .easeIn(duration: 0.10) : .easeIn(duration: 0.15)
        }

        static func overlay(isPresented: Bool, reduceMotion: Bool) -> Animation {
            isPresented ? overlayIn(reduceMotion: reduceMotion) : overlayOut(reduceMotion: reduceMotion)
        }

        static func surfaceCrossfade(reduceMotion: Bool) -> Animation {
            reduceMotion ? .easeOut(duration: 0.15) : .easeInOut(duration: 0.24)
        }
    }

    enum Interaction {
        static let iconPressScale: CGFloat = 0.93
        static let pillPressScale: CGFloat = 0.965
        static let buttonPressScale: CGFloat = 0.975
        static let cardPressScale: CGFloat = 0.985

        static let neutralHoverFill = Color.primary.opacity(0.065)
        static let neutralPressedFill = Color.primary.opacity(0.115)
        static let neutralHoverBorder = Color.primary.opacity(0.18)

        static let minIconHitTarget: CGFloat = 24
    }
}

// MARK: - Safe Pointing-Hand Cursor Modifier (Leak-Free)

@MainActor
private final class CursorPushState: ObservableObject {
    nonisolated(unsafe) var isPushed: Bool = false

    deinit {
        if isPushed {
            Task { @MainActor in
                NSCursor.pop()
            }
        }
    }
}

@MainActor
private final class HoverUIState: ObservableObject {
    @Published var isHovered: Bool = false
}

private struct InteractiveCursorModifier: ViewModifier {
    let enabled: Bool
    @StateObject private var state = CursorPushState()

    func body(content: Content) -> some View {
        content
            .onHover { hovering in
                updateCursor(shouldPush: enabled && hovering)
            }
            .onChange(of: enabled) { _, newEnabled in
                if !newEnabled {
                    updateCursor(shouldPush: false)
                }
            }
            .onDisappear {
                updateCursor(shouldPush: false)
            }
    }

    private func updateCursor(shouldPush: Bool) {
        guard shouldPush != state.isPushed else { return }
        if shouldPush {
            NSCursor.pointingHand.push()
            state.isPushed = true
        } else {
            NSCursor.pop()
            state.isPushed = false
        }
    }
}

extension View {
    func interactiveCursor(_ enabled: Bool = true) -> some View {
        modifier(InteractiveCursorModifier(enabled: enabled))
    }
}

// MARK: - Card Hover Environment Propagation

private struct IsCardHoveredKey: EnvironmentKey {
    static let defaultValue: Bool = false
}

extension EnvironmentValues {
    var isCardHovered: Bool {
        get { self[IsCardHoveredKey.self] }
        set { self[IsCardHoveredKey.self] = newValue }
    }
}

// MARK: - 1. InteractiveGhostButtonStyle

struct InteractiveGhostButtonStyle: ButtonStyle {
    var tint: Color = .primary
    var defaultForeground: Color = .secondary
    var cornerRadius: CGFloat = AppTheme.Radius.sm
    var horizontalPadding: CGFloat = 6
    var verticalPadding: CGFloat = 3
    var isDestructive: Bool = false
    var isActive: Bool = false
    var activeFill: Color? = nil

    func makeBody(configuration: Configuration) -> some View {
        BodyView(
            configuration: configuration,
            tint: isDestructive ? .red : tint,
            defaultForeground: defaultForeground,
            cornerRadius: cornerRadius,
            horizontalPadding: horizontalPadding,
            verticalPadding: verticalPadding,
            isActive: isActive,
            activeFill: activeFill
        )
    }

    private struct BodyView: View {
        let configuration: Configuration
        let tint: Color
        let defaultForeground: Color
        let cornerRadius: CGFloat
        let horizontalPadding: CGFloat
        let verticalPadding: CGFloat
        let isActive: Bool
        let activeFill: Color?

        @Environment(\.isEnabled) private var isEnabled
        @Environment(\.accessibilityReduceMotion) private var reduceMotion
        @StateObject private var hoverState = HoverUIState()

        var body: some View {
            configuration.label
                .foregroundStyle(foregroundColor)
                .padding(.horizontal, horizontalPadding)
                .padding(.vertical, verticalPadding)
                .background(
                    RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                        .fill(backgroundColor)
                )
                .scaleEffect((configuration.isPressed && !reduceMotion) ? 0.96 : 1.0)
                .opacity(isEnabled ? 1.0 : 0.42)
                .contentShape(RoundedRectangle(cornerRadius: cornerRadius, style: .continuous))
                .onHover { hovering in
                    hoverState.isHovered = hovering
                }
                .interactiveCursor(isEnabled)
                .animation(AppTheme.Motion.hover, value: hoverState.isHovered)
                .animation(AppTheme.Motion.press(isPressed: configuration.isPressed, reduceMotion: reduceMotion), value: configuration.isPressed)
                .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: isActive)
        }

        private var foregroundColor: Color {
            if !isEnabled { return .secondary }
            if isActive { return tint == .primary ? .primary : tint }
            if configuration.isPressed || hoverState.isHovered {
                return tint == .primary ? .primary : tint
            }
            return defaultForeground
        }

        private var backgroundColor: Color {
            guard isEnabled else { return .clear }
            if configuration.isPressed {
                return tint == .primary ? AppTheme.Interaction.neutralPressedFill : tint.opacity(0.18)
            }
            if hoverState.isHovered {
                return tint == .primary ? AppTheme.Interaction.neutralHoverFill : tint.opacity(0.11)
            }
            if isActive {
                return activeFill ?? (tint == .primary ? AppTheme.Interaction.neutralHoverFill : tint.opacity(0.12))
            }
            return .clear
        }
    }
}

// MARK: - 2. InteractiveIconCircleButtonStyle

struct InteractiveIconCircleButtonStyle: ButtonStyle {
    var tint: Color = .secondary
    var hoverTint: Color? = nil
    var size: CGFloat = AppTheme.Interaction.minIconHitTarget
    var isDestructive: Bool = false

    func makeBody(configuration: Configuration) -> some View {
        BodyView(
            configuration: configuration,
            tint: tint,
            hoverTint: isDestructive ? .red : (hoverTint ?? .primary),
            size: max(size, AppTheme.Interaction.minIconHitTarget),
            isDestructive: isDestructive
        )
    }

    private struct BodyView: View {
        let configuration: Configuration
        let tint: Color
        let hoverTint: Color
        let size: CGFloat
        let isDestructive: Bool

        @Environment(\.isEnabled) private var isEnabled
        @Environment(\.accessibilityReduceMotion) private var reduceMotion
        @StateObject private var hoverState = HoverUIState()

        var body: some View {
            configuration.label
                .foregroundStyle(foregroundColor)
                .frame(width: size, height: size)
                .background(
                    Circle()
                        .fill(backgroundColor)
                )
                .scaleEffect((configuration.isPressed && !reduceMotion) ? AppTheme.Interaction.iconPressScale : 1.0)
                .opacity(isEnabled ? 1.0 : 0.38)
                .contentShape(Circle())
                .onHover { hovering in
                    hoverState.isHovered = hovering
                }
                .interactiveCursor(isEnabled)
                .animation(AppTheme.Motion.hover, value: hoverState.isHovered)
                .animation(AppTheme.Motion.press(isPressed: configuration.isPressed, reduceMotion: reduceMotion), value: configuration.isPressed)
        }

        private var foregroundColor: Color {
            if !isEnabled { return .secondary }
            if configuration.isPressed || hoverState.isHovered {
                return hoverTint
            }
            return tint
        }

        private var backgroundColor: Color {
            guard isEnabled else { return .clear }
            if configuration.isPressed {
                return isDestructive ? Color.red.opacity(0.20) : AppTheme.Interaction.neutralPressedFill
            }
            if hoverState.isHovered {
                return isDestructive ? Color.red.opacity(0.12) : AppTheme.Interaction.neutralHoverFill
            }
            return .clear
        }
    }
}

// MARK: - 3. InteractivePillButtonStyle

struct InteractivePillButtonStyle: ButtonStyle {
    var tint: Color = .accentColor
    var isEmphasized: Bool = false
    var elevated: Bool = false
    var useMaterial: Bool = false
    var cornerRadius: CGFloat? = nil
    var horizontalPadding: CGFloat = 10
    var verticalPadding: CGFloat = 4
    var isInteractive: Bool = true
    var fillOpacity: Double? = nil
    var borderOpacity: Double? = nil

    func makeBody(configuration: Configuration) -> some View {
        BodyView(
            configuration: configuration,
            tint: tint,
            isEmphasized: isEmphasized,
            elevated: elevated,
            useMaterial: useMaterial,
            cornerRadius: cornerRadius,
            horizontalPadding: horizontalPadding,
            verticalPadding: verticalPadding,
            isInteractive: isInteractive,
            fillOpacity: fillOpacity,
            borderOpacity: borderOpacity
        )
    }

    private struct BodyView: View {
        let configuration: Configuration
        let tint: Color
        let isEmphasized: Bool
        let elevated: Bool
        let useMaterial: Bool
        let cornerRadius: CGFloat?
        let horizontalPadding: CGFloat
        let verticalPadding: CGFloat
        let isInteractive: Bool
        let fillOpacity: Double?
        let borderOpacity: Double?

        @Environment(\.isEnabled) private var isEnabled
        @Environment(\.accessibilityReduceMotion) private var reduceMotion
        @StateObject private var hoverState = HoverUIState()

        private var activeInteractive: Bool {
            isEnabled && isInteractive
        }

        var body: some View {
            let isHovered = hoverState.isHovered
            let strokeWidth: CGFloat = isEmphasized ? 1.0 : 0.75

            configuration.label
                .padding(.horizontal, horizontalPadding)
                .padding(.vertical, verticalPadding)
                .background {
                    if let cornerRadius {
                        if useMaterial {
                            RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                                .fill(.regularMaterial)
                                .overlay(
                                    RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                                        .fill(overlayFillColor(isHovered: isHovered))
                                )
                        } else {
                            RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                                .fill(baseFillColor(isHovered: isHovered))
                        }
                    } else {
                        if useMaterial {
                            Capsule()
                                .fill(.regularMaterial)
                                .overlay(
                                    Capsule()
                                        .fill(overlayFillColor(isHovered: isHovered))
                                )
                        } else {
                            Capsule()
                                .fill(baseFillColor(isHovered: isHovered))
                        }
                    }
                }
                .overlay {
                    if let cornerRadius {
                        RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                            .strokeBorder(borderColor(isHovered: isHovered), lineWidth: strokeWidth)
                    } else {
                        Capsule()
                            .strokeBorder(borderColor(isHovered: isHovered), lineWidth: strokeWidth)
                    }
                }
                .shadow(
                    color: elevated ? Color.black.opacity(isHovered && activeInteractive ? 0.16 : 0.10) : .clear,
                    radius: elevated ? (isHovered && activeInteractive ? 10 : 8) : 0,
                    y: elevated ? (isHovered && activeInteractive ? 4 : 3) : 0
                )
                .scaleEffect((configuration.isPressed && activeInteractive && !reduceMotion) ? AppTheme.Interaction.pillPressScale : 1.0)
                .opacity(isEnabled ? 1.0 : 0.45)
                .contentShape(RoundedRectangle(cornerRadius: cornerRadius ?? 999, style: .continuous))
                .onHover { hovering in
                    hoverState.isHovered = hovering
                }
                .interactiveCursor(activeInteractive)
                .animation(AppTheme.Motion.hover, value: hoverState.isHovered)
                .animation(AppTheme.Motion.press(isPressed: configuration.isPressed, reduceMotion: reduceMotion), value: configuration.isPressed)
        }

        private func baseFillColor(isHovered: Bool) -> Color {
            let defaultFill: Color
            if let fillOpacity {
                defaultFill = tint.opacity(fillOpacity)
            } else {
                defaultFill = isEmphasized ? tint.opacity(0.12) : AppTheme.subtleFill
            }
            guard activeInteractive else { return defaultFill }
            if configuration.isPressed {
                return isEmphasized ? tint.opacity(0.22) : AppTheme.Interaction.neutralPressedFill
            }
            if isHovered {
                return isEmphasized ? tint.opacity(0.17) : Color.primary.opacity(0.085)
            }
            return defaultFill
        }

        private func overlayFillColor(isHovered: Bool) -> Color {
            guard activeInteractive else { return isEmphasized ? tint.opacity(0.08) : .clear }
            if configuration.isPressed {
                return isEmphasized ? tint.opacity(0.16) : Color.primary.opacity(0.08)
            }
            if isHovered {
                return isEmphasized ? tint.opacity(0.10) : Color.primary.opacity(0.04)
            }
            return isEmphasized ? tint.opacity(0.05) : .clear
        }

        private func borderColor(isHovered: Bool) -> Color {
            guard isEnabled else { return AppTheme.subtleBorder.opacity(0.6) }
            if activeInteractive && (isHovered || configuration.isPressed) {
                return isEmphasized ? tint.opacity(0.55) : tint.opacity(0.42)
            }
            if let borderOpacity {
                return tint.opacity(borderOpacity)
            }
            return isEmphasized ? tint.opacity(0.38) : AppTheme.subtleBorder
        }
    }
}

// MARK: - 4. InteractiveActionButtonStyle

struct InteractiveActionButtonStyle: ButtonStyle {
    enum Variant {
        case primary
        case secondary
        case destructive
        case destructiveSecondary
    }

    var variant: Variant = .primary
    var tint: Color = .accentColor
    var controlSize: ControlSize = .regular
    var minWidth: CGFloat? = nil
    var fullWidth: Bool = false

    func makeBody(configuration: Configuration) -> some View {
        BodyView(
            configuration: configuration,
            variant: variant,
            tint: tint,
            controlSize: controlSize,
            minWidth: minWidth,
            fullWidth: fullWidth
        )
    }

    private struct BodyView: View {
        let configuration: Configuration
        let variant: Variant
        let tint: Color
        let controlSize: ControlSize
        let minWidth: CGFloat?
        let fullWidth: Bool

        @Environment(\.isEnabled) private var isEnabled
        @Environment(\.accessibilityReduceMotion) private var reduceMotion
        @StateObject private var hoverState = HoverUIState()

        private var horizontalPadding: CGFloat {
            switch controlSize {
            case .mini: return 7
            case .small: return 10
            case .large: return 16
            default: return 13
            }
        }

        private var verticalPadding: CGFloat {
            switch controlSize {
            case .mini: return 3
            case .small: return 5
            case .large: return 8
            default: return 6
            }
        }

        private var cornerRadius: CGFloat {
            switch controlSize {
            case .mini: return AppTheme.Radius.xs + 1
            case .small: return AppTheme.Radius.sm
            default: return AppTheme.Radius.md
            }
        }

        private var font: Font {
            switch controlSize {
            case .mini: return .caption2.weight(.medium)
            case .small: return .caption.weight(.medium)
            case .large: return .body.weight(.semibold)
            default: return .callout.weight(.medium)
            }
        }

        private var effectiveTint: Color {
            switch variant {
            case .destructive, .destructiveSecondary: return .red
            case .primary, .secondary: return tint
            }
        }

        private var isFilled: Bool {
            variant == .primary || variant == .destructive
        }

        var body: some View {
            configuration.label
                .font(font)
                .foregroundStyle(foregroundColor)
                .padding(.horizontal, horizontalPadding)
                .padding(.vertical, verticalPadding)
                .frame(minWidth: minWidth, maxWidth: fullWidth ? .infinity : nil)
                .background {
                    RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                        .fill(backgroundFill)
                        .overlay(
                            RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                                .fill(stateSheenOverlay)
                        )
                }
                .overlay(
                    RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                        .strokeBorder(borderColor, lineWidth: isFilled ? 0.75 : 1.0)
                )
                .scaleEffect((configuration.isPressed && isEnabled && !reduceMotion) ? AppTheme.Interaction.buttonPressScale : 1.0)
                .opacity(isEnabled ? 1.0 : 0.48)
                .contentShape(RoundedRectangle(cornerRadius: cornerRadius, style: .continuous))
                .onHover { hovering in
                    hoverState.isHovered = hovering
                }
                .interactiveCursor(isEnabled)
                .animation(AppTheme.Motion.hover, value: hoverState.isHovered)
                .animation(AppTheme.Motion.press(isPressed: configuration.isPressed, reduceMotion: reduceMotion), value: configuration.isPressed)
        }

        private var foregroundColor: Color {
            if isFilled {
                return .white
            }
            if variant == .destructiveSecondary {
                return .red
            }
            return .primary
        }

        private var backgroundFill: Color {
            if isFilled {
                return effectiveTint
            }
            return AppTheme.cardSurface
        }

        private var stateSheenOverlay: Color {
            guard isEnabled else { return .clear }
            if isFilled {
                if configuration.isPressed { return Color.black.opacity(0.12) }
                if hoverState.isHovered { return Color.white.opacity(0.10) }
                return .clear
            } else {
                if configuration.isPressed { return effectiveTint.opacity(0.16) }
                if hoverState.isHovered { return effectiveTint.opacity(0.09) }
                return .clear
            }
        }

        private var borderColor: Color {
            if isFilled {
                return (hoverState.isHovered && isEnabled) ? Color.white.opacity(0.28) : Color.black.opacity(0.08)
            }
            if !isEnabled { return AppTheme.subtleBorder.opacity(0.6) }
            if configuration.isPressed || hoverState.isHovered {
                return effectiveTint.opacity(0.45)
            }
            return variant == .destructiveSecondary ? Color.red.opacity(0.32) : AppTheme.subtleBorder
        }
    }
}

// MARK: - 5. InteractiveCardButtonStyle

struct InteractiveCardButtonStyle: ButtonStyle {
    var tint: Color = .accentColor
    var cornerRadius: CGFloat = AppTheme.Radius.lg
    var isSelected: Bool = false
    var baseFill: Color? = nil
    var borderColor: Color? = nil
    var hoverScale: CGFloat = 1.0
    var drawsChrome: Bool = true

    func makeBody(configuration: Configuration) -> some View {
        BodyView(
            configuration: configuration,
            tint: tint,
            cornerRadius: cornerRadius,
            isSelected: isSelected,
            baseFill: baseFill,
            borderColor: borderColor,
            hoverScale: hoverScale,
            drawsChrome: drawsChrome
        )
    }

    private struct BodyView: View {
        let configuration: Configuration
        let tint: Color
        let cornerRadius: CGFloat
        let isSelected: Bool
        let baseFill: Color?
        let borderColor: Color?
        let hoverScale: CGFloat
        let drawsChrome: Bool

        @Environment(\.isEnabled) private var isEnabled
        @Environment(\.accessibilityReduceMotion) private var reduceMotion
        @StateObject private var hoverState = HoverUIState()

        private var currentScale: CGFloat {
            guard isEnabled, !reduceMotion else { return 1.0 }
            if configuration.isPressed { return AppTheme.Interaction.cardPressScale }
            if hoverState.isHovered { return hoverScale }
            return 1.0
        }

        var body: some View {
            let isHovered = hoverState.isHovered
            configuration.label
                .environment(\.isCardHovered, isEnabled && isHovered)
                .background {
                    if drawsChrome {
                        RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                            .fill(resolvedFill)
                            .overlay(
                                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                                    .fill(interactionOverlay)
                            )
                    } else {
                        RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                            .fill(interactionOverlay)
                    }
                }
                .overlay {
                    if drawsChrome {
                        RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                            .strokeBorder(resolvedBorder, lineWidth: isSelected ? 1.5 : 0.85)
                    } else if isEnabled && isHovered {
                        RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                            .strokeBorder(tint.opacity(0.32), lineWidth: 0.85)
                    }
                }
                .scaleEffect(currentScale)
                .opacity(isEnabled ? 1.0 : 0.5)
                .contentShape(RoundedRectangle(cornerRadius: cornerRadius, style: .continuous))
                .onHover { hovering in
                    hoverState.isHovered = hovering
                }
                .interactiveCursor(isEnabled)
                .animation(AppTheme.Motion.hover, value: hoverState.isHovered)
                .animation(AppTheme.Motion.press(isPressed: configuration.isPressed, reduceMotion: reduceMotion), value: configuration.isPressed)
        }

        private var resolvedFill: Color {
            if let baseFill { return baseFill }
            return isSelected ? tint.opacity(0.10) : AppTheme.subtleFill
        }

        private var interactionOverlay: Color {
            guard isEnabled else { return .clear }
            if configuration.isPressed {
                return tint.opacity(0.10)
            }
            if hoverState.isHovered {
                return drawsChrome ? Color.primary.opacity(0.035) : tint.opacity(0.07)
            }
            return .clear
        }

        private var resolvedBorder: Color {
            if isSelected { return tint }
            if isEnabled && (hoverState.isHovered || configuration.isPressed) {
                return tint.opacity(0.38)
            }
            return borderColor ?? AppTheme.subtleBorder
        }
    }
}

// MARK: - 6. InteractiveAvatarButtonStyle

struct InteractiveAvatarButtonStyle: ButtonStyle {
    var tint: Color = .accentColor

    func makeBody(configuration: Configuration) -> some View {
        BodyView(configuration: configuration, tint: tint)
    }

    private struct BodyView: View {
        let configuration: Configuration
        let tint: Color

        @Environment(\.isEnabled) private var isEnabled
        @Environment(\.accessibilityReduceMotion) private var reduceMotion
        @StateObject private var hoverState = HoverUIState()

        var body: some View {
            configuration.label
                .scaleEffect((hoverState.isHovered && !configuration.isPressed && isEnabled && !reduceMotion) ? 1.06 : 1.0)
                .overlay(
                    Circle()
                        .strokeBorder(tint.opacity(hoverState.isHovered && isEnabled ? 0.55 : 0.0), lineWidth: 1.5)
                )
                .scaleEffect((configuration.isPressed && isEnabled && !reduceMotion) ? AppTheme.Interaction.iconPressScale : 1.0)
                .opacity(isEnabled ? 1.0 : 0.48)
                .contentShape(Circle())
                .onHover { hovering in
                    hoverState.isHovered = hovering
                }
                .interactiveCursor(isEnabled)
                .animation(AppTheme.Motion.hover, value: hoverState.isHovered)
                .animation(AppTheme.Motion.press(isPressed: configuration.isPressed, reduceMotion: reduceMotion), value: configuration.isPressed)
        }
    }
}

// MARK: - Width-Locked AsyncActionButton

struct AsyncActionButton<LabelContent: View>: View {
    let isLoading: Bool
    var loadingTitle: String? = nil
    var succeeded: Bool = false
    var succeededTitle: String? = nil
    var spinnerTint: Color = .white
    var isDisabled: Bool = false
    let action: () -> Void
    @ViewBuilder let label: () -> LabelContent

    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        Button(action: action) {
            ZStack {
                label()
                    .opacity(isLoading || succeeded ? 0 : 1)

                if isLoading {
                    HStack(spacing: 5) {
                        RotatingArcSpinner(size: 12, lineWidth: 1.8, tint: spinnerTint)
                        if let loadingTitle {
                            Text(loadingTitle)
                                .lineLimit(1)
                        }
                    }
                    .transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.92)))
                } else if succeeded {
                    HStack(spacing: 4) {
                        Image(systemName: "checkmark")
                            .font(.caption.weight(.bold))
                        if let succeededTitle {
                            Text(succeededTitle)
                                .lineLimit(1)
                        }
                    }
                    .transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.92)))
                }
            }
            .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: isLoading)
            .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: succeeded)
        }
        .disabled(isLoading || isDisabled)
    }
}

// MARK: - GPU-Composited RotatingArcSpinner

@MainActor
private final class SpinnerAnimationState: ObservableObject {
    @Published var isSpinning: Bool = false
    @Published var isPulsing: Bool = false
}

struct RotatingArcSpinner: View {
    var size: CGFloat = 14
    var lineWidth: CGFloat = 1.8
    var tint: Color = .accentColor

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @StateObject private var anim = SpinnerAnimationState()

    var body: some View {
        ZStack {
            Circle()
                .stroke(tint.opacity(0.18), lineWidth: lineWidth)

            if reduceMotion {
                Circle()
                    .trim(from: 0.0, to: 0.72)
                    .stroke(tint, style: StrokeStyle(lineWidth: lineWidth, lineCap: .round))
                    .rotationEffect(.degrees(-90))
                    .opacity(anim.isPulsing ? 1.0 : 0.35)
            } else {
                Circle()
                    .trim(from: 0.08, to: 0.86)
                    .stroke(
                        AngularGradient(
                            gradient: Gradient(colors: [tint.opacity(0.06), tint]),
                            center: .center,
                            startAngle: .degrees(28),
                            endAngle: .degrees(310)
                        ),
                        style: StrokeStyle(lineWidth: lineWidth, lineCap: .round)
                    )
                    .rotationEffect(.degrees(anim.isSpinning ? 360 : 0))
            }
        }
        .frame(width: size, height: size)
        .onAppear {
            startAnimation()
        }
        .onChange(of: reduceMotion) { _, _ in
            anim.isSpinning = false
            anim.isPulsing = false
            startAnimation()
        }
        .onDisappear {
            anim.isSpinning = false
            anim.isPulsing = false
        }
        .accessibilityHidden(true)
    }

    private func startAnimation() {
        if reduceMotion {
            withAnimation(AppTheme.Motion.spinnerPulse) {
                anim.isPulsing = true
            }
        } else {
            withAnimation(AppTheme.Motion.spinnerRotation) {
                anim.isSpinning = true
            }
        }
    }
}

// MARK: - PulsingTypingIndicator (AI Thinking / Queued)

@MainActor
private final class TypingIndicatorState: ObservableObject {
    @Published var animate: Bool = false
}

struct PulsingTypingIndicator: View {
    var tint: Color = .secondary
    var dotSize: CGFloat = 5

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @StateObject private var state = TypingIndicatorState()

    var body: some View {
        HStack(spacing: dotSize * 0.75) {
            ForEach(0..<3, id: \.self) { idx in
                Circle()
                    .fill(tint)
                    .frame(width: dotSize, height: dotSize)
                    .opacity(state.animate ? 1.0 : 0.30)
                    .offset(y: (!reduceMotion && state.animate) ? -2.0 : 0.0)
                    .animation(
                        .easeInOut(duration: 0.55)
                            .repeatForever(autoreverses: true)
                            .delay(Double(idx) * 0.15),
                        value: state.animate
                    )
            }
        }
        .onAppear {
            state.animate = true
        }
        .onDisappear {
            state.animate = false
        }
        .accessibilityHidden(true)
    }
}

// MARK: - PulsingDotIndicator (Unread / Live Indicator)

@MainActor
private final class PulsingDotState: ObservableObject {
    @Published var pulsing: Bool = false
}

struct PulsingDotIndicator: View {
    var color: Color = .accentColor
    var size: CGFloat = 6

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @StateObject private var state = PulsingDotState()

    var body: some View {
        ZStack {
            if !reduceMotion {
                Circle()
                    .fill(color.opacity(0.32))
                    .frame(width: size, height: size)
                    .scaleEffect(state.pulsing ? 2.1 : 1.0)
                    .opacity(state.pulsing ? 0.0 : 0.75)
            }
            Circle()
                .fill(color)
                .frame(width: size, height: size)
                .opacity(reduceMotion ? (state.pulsing ? 1.0 : 0.55) : 1.0)
        }
        .frame(width: size + 4, height: size + 4)
        .onAppear {
            withAnimation(.easeOut(duration: 1.35).repeatForever(autoreverses: reduceMotion)) {
                state.pulsing = true
            }
        }
        .onDisappear {
            state.pulsing = false
        }
        .accessibilityHidden(true)
    }
}

// MARK: - ChatHistorySkeletonView (Cold-Load Conversation Skeleton)

@MainActor
private final class SkeletonShimmerState: ObservableObject {
    @Published var shimmerPhase: CGFloat = -0.8
}

struct ChatHistorySkeletonView: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @StateObject private var state = SkeletonShimmerState()

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            HStack {
                Spacer()
                HStack(spacing: 7) {
                    RotatingArcSpinner(size: 13, lineWidth: 1.8, tint: .accentColor)
                    Text("正在加载历史对话…")
                        .font(.caption.weight(.medium))
                        .foregroundStyle(.secondary)
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 5)
                .background(AppTheme.subtleFill, in: Capsule())
                .overlay(
                    Capsule().strokeBorder(AppTheme.subtleBorder, lineWidth: 0.75)
                )
                Spacer()
            }
            .padding(.top, 8)

            // 4 alternating skeleton messages
            skeletonUserBubble(widthRatio: 0.38)
            skeletonAgentBubble(lineWidths: [0.68, 0.56, 0.34])
            skeletonUserBubble(widthRatio: 0.46)
            skeletonAgentBubble(lineWidths: [0.62, 0.48])
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.top, 6)
        .onAppear {
            guard !reduceMotion else { return }
            withAnimation(.linear(duration: 1.4).repeatForever(autoreverses: false)) {
                state.shimmerPhase = 1.6
            }
        }
        .onDisappear {
            state.shimmerPhase = -0.8
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("正在加载历史对话")
    }

    private func skeletonUserBubble(widthRatio: CGFloat) -> some View {
        HStack {
            Spacer(minLength: 80)
            VStack(alignment: .trailing, spacing: 6) {
                shimmerBar(width: 220 * widthRatio / 0.4, height: 12)
                shimmerBar(width: 140 * widthRatio / 0.4, height: 12)
            }
            .padding(.horizontal, 13)
            .padding(.vertical, 10)
            .background(Color.accentColor.opacity(0.08), in: RoundedRectangle(cornerRadius: AppTheme.Radius.xl))
            .overlay(
                RoundedRectangle(cornerRadius: AppTheme.Radius.xl)
                    .strokeBorder(Color.accentColor.opacity(0.14), lineWidth: 0.75)
            )
        }
    }

    private func skeletonAgentBubble(lineWidths: [CGFloat]) -> some View {
        HStack(alignment: .top, spacing: 10) {
            Circle()
                .fill(Color.secondary.opacity(0.16))
                .frame(width: 28, height: 28)

            VStack(alignment: .leading, spacing: 7) {
                shimmerBar(width: 84, height: 10)
                VStack(alignment: .leading, spacing: 7) {
                    ForEach(Array(lineWidths.enumerated()), id: \.offset) { _, ratio in
                        shimmerBar(width: max(120, 420 * ratio), height: 12)
                    }
                }
                .padding(.horizontal, 13)
                .padding(.vertical, 11)
                .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: AppTheme.Radius.xl))
                .overlay(
                    RoundedRectangle(cornerRadius: AppTheme.Radius.xl)
                        .strokeBorder(AppTheme.subtleBorder.opacity(0.75), lineWidth: 0.75)
                )
            }
            Spacer(minLength: 48)
        }
    }

    private func shimmerBar(width: CGFloat, height: CGFloat) -> some View {
        RoundedRectangle(cornerRadius: height / 2, style: .continuous)
            .fill(Color.secondary.opacity(0.15))
            .frame(width: width, height: height)
            .overlay {
                if !reduceMotion {
                    GeometryReader { geo in
                        LinearGradient(
                            gradient: Gradient(colors: [
                                Color.clear,
                                Color.primary.opacity(0.08),
                                Color.clear
                            ]),
                            startPoint: .leading,
                            endPoint: .trailing
                        )
                        .frame(width: geo.size.width * 0.55)
                        .offset(x: geo.size.width * state.shimmerPhase)
                    }
                    .clipShape(RoundedRectangle(cornerRadius: height / 2, style: .continuous))
                }
            }
    }
}

// MARK: - Search Target Pulse Border Modifier

@MainActor
private final class SearchPulseState: ObservableObject {
    @Published var pulseStep: Bool = false
}

struct SearchHighlightPulseModifier: ViewModifier {
    let isHighlighted: Bool
    let cornerRadius: CGFloat
    let baseBorderColor: Color

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @StateObject private var state = SearchPulseState()

    func body(content: Content) -> some View {
        content
            .overlay(
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .strokeBorder(
                        isHighlighted
                            ? Color.accentColor.opacity(state.pulseStep ? 0.95 : 0.45)
                            : baseBorderColor,
                        lineWidth: isHighlighted ? 2.0 : 0.85
                    )
            )
            .shadow(
                color: isHighlighted ? Color.accentColor.opacity(state.pulseStep ? 0.28 : 0.12) : .clear,
                radius: isHighlighted ? 6 : 0,
                y: isHighlighted ? 2 : 0
            )
            .onChange(of: isHighlighted) { _, highlighted in
                if highlighted && !reduceMotion {
                    state.pulseStep = true
                    withAnimation(.easeInOut(duration: 0.35).repeatCount(4, autoreverses: true)) {
                        state.pulseStep = false
                    }
                } else {
                    state.pulseStep = highlighted
                }
            }
            .onAppear {
                if isHighlighted {
                    if reduceMotion {
                        state.pulseStep = true
                    } else {
                        state.pulseStep = true
                        withAnimation(.easeInOut(duration: 0.35).repeatCount(4, autoreverses: true)) {
                            state.pulseStep = false
                        }
                    }
                }
            }
            .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: isHighlighted)
    }
}

extension View {
    func searchHighlightBorder(
        isHighlighted: Bool,
        cornerRadius: CGFloat = AppTheme.Radius.xl,
        baseBorderColor: Color
    ) -> some View {
        modifier(SearchHighlightPulseModifier(
            isHighlighted: isHighlighted,
            cornerRadius: cornerRadius,
            baseBorderColor: baseBorderColor
        ))
    }
}
