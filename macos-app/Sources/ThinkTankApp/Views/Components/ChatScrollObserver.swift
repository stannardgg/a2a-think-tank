import AppKit
import SwiftUI

/// Snapshot of real-time scroll geometry read directly from macOS `NSScrollView`.
struct ChatScrollMetrics: Equatable, Sendable {
    let distanceFromTop: CGFloat
    let distanceFromBottom: CGFloat
    let contentHeight: CGFloat
    let viewportHeight: CGFloat
    let isScrollingUpward: Bool
}

/// Controller holding a weak reference to the backing `NSScrollView` for exact scroll-offset restoration
/// without fighting SwiftUI's ScrollViewProxy or user trackpad gestures.
@MainActor
final class ChatScrollController {
    weak var scrollView: NSScrollView?

    /// Restores a saved `distanceFromBottom` directly on the backing `NSScrollView` clipView.
    func restoreDistanceFromBottom(_ distanceFromBottom: CGFloat) {
        guard let scrollView, let docView = scrollView.documentView else { return }
        let clipView = scrollView.contentView
        let docBounds = docView.bounds
        let visibleHeight = clipView.bounds.height
        guard docBounds.height > visibleHeight else { return }

        let maxScrollY = docBounds.height - visibleHeight
        let clampedDist = min(max(0, distanceFromBottom), maxScrollY)
        let targetY: CGFloat
        if docView.isFlipped {
            targetY = docBounds.maxY - visibleHeight - clampedDist
        } else {
            targetY = docBounds.minY + clampedDist
        }
        clipView.scroll(to: NSPoint(x: clipView.bounds.origin.x, y: targetY))
        scrollView.reflectScrolledClipView(clipView)
    }

    /// Reads current exact distance from bottom (returns nil if scrollView is not attached yet).
    func currentDistanceFromBottom() -> CGFloat? {
        guard let scrollView, let docView = scrollView.documentView else { return nil }
        let docBounds = docView.bounds
        let visibleRect = scrollView.contentView.documentVisibleRect
        if docView.isFlipped {
            return max(0, docBounds.maxY - visibleRect.maxY)
        } else {
            return max(0, visibleRect.minY - docBounds.minY)
        }
    }
}

/// Zero-size `NSViewRepresentable` placed inside a SwiftUI `ScrollView` to introspect its enclosing
/// `NSScrollView` on macOS. Provides pixel-accurate bottom/top proximity, instant user scroll-up detection
/// (eliminating scroll-fighting during agent streaming), and exact scroll offset restoration.
struct ChatScrollObserver: NSViewRepresentable {
    let controller: ChatScrollController
    let onMetricsChange: (ChatScrollMetrics) -> Void
    let onUserLiveScrollStart: () -> Void
    let onUserLiveScrollEnd: (ChatScrollMetrics) -> Void

    func makeCoordinator() -> Coordinator {
        Coordinator(
            controller: controller,
            onMetricsChange: onMetricsChange,
            onUserLiveScrollStart: onUserLiveScrollStart,
            onUserLiveScrollEnd: onUserLiveScrollEnd
        )
    }

    func makeNSView(context: Context) -> ObserverHostView {
        let view = ObserverHostView()
        view.onAttachScrollView = { [weak coordinator = context.coordinator] scrollView in
            coordinator?.attach(to: scrollView)
        }
        return view
    }

    func updateNSView(_ nsView: ObserverHostView, context: Context) {
        context.coordinator.onMetricsChange = onMetricsChange
        context.coordinator.onUserLiveScrollStart = onUserLiveScrollStart
        context.coordinator.onUserLiveScrollEnd = onUserLiveScrollEnd
        context.coordinator.controller = controller
        if let sv = nsView.enclosingScrollView {
            context.coordinator.attach(to: sv)
        }
    }

    static func dismantleNSView(_ nsView: ObserverHostView, coordinator: Coordinator) {
        coordinator.detach()
    }

    final class ObserverHostView: NSView {
        var onAttachScrollView: ((NSScrollView) -> Void)?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            if let sv = enclosingScrollView {
                onAttachScrollView?(sv)
            }
        }

        override func viewDidMoveToSuperview() {
            super.viewDidMoveToSuperview()
            if let sv = enclosingScrollView {
                onAttachScrollView?(sv)
            }
        }
    }

    @MainActor
    final class Coordinator: NSObject {
        var controller: ChatScrollController
        var onMetricsChange: (ChatScrollMetrics) -> Void
        var onUserLiveScrollStart: () -> Void
        var onUserLiveScrollEnd: (ChatScrollMetrics) -> Void

        private weak var observedScrollView: NSScrollView?
        private nonisolated(unsafe) var boundsObserver: NSObjectProtocol?
        private nonisolated(unsafe) var liveStartObserver: NSObjectProtocol?
        private nonisolated(unsafe) var liveEndObserver: NSObjectProtocol?
        private var lastDistanceFromBottom: CGFloat = 0

        init(
            controller: ChatScrollController,
            onMetricsChange: @escaping (ChatScrollMetrics) -> Void,
            onUserLiveScrollStart: @escaping () -> Void,
            onUserLiveScrollEnd: @escaping (ChatScrollMetrics) -> Void
        ) {
            self.controller = controller
            self.onMetricsChange = onMetricsChange
            self.onUserLiveScrollStart = onUserLiveScrollStart
            self.onUserLiveScrollEnd = onUserLiveScrollEnd
        }

        deinit {
            let nc = NotificationCenter.default
            if let boundsObserver { nc.removeObserver(boundsObserver) }
            if let liveStartObserver { nc.removeObserver(liveStartObserver) }
            if let liveEndObserver { nc.removeObserver(liveEndObserver) }
        }

        func attach(to scrollView: NSScrollView) {
            controller.scrollView = scrollView
            guard observedScrollView !== scrollView else { return }
            detach()
            observedScrollView = scrollView

            let clipView = scrollView.contentView
            clipView.postsBoundsChangedNotifications = true

            let nc = NotificationCenter.default
            boundsObserver = nc.addObserver(
                forName: NSView.boundsDidChangeNotification,
                object: clipView,
                queue: .main
            ) { [weak self] _ in
                Task { @MainActor [weak self] in
                    self?.emitMetrics(isEndEvent: false)
                }
            }

            liveStartObserver = nc.addObserver(
                forName: NSScrollView.willStartLiveScrollNotification,
                object: scrollView,
                queue: .main
            ) { [weak self] _ in
                Task { @MainActor [weak self] in
                    self?.onUserLiveScrollStart()
                }
            }

            liveEndObserver = nc.addObserver(
                forName: NSScrollView.didEndLiveScrollNotification,
                object: scrollView,
                queue: .main
            ) { [weak self] _ in
                Task { @MainActor [weak self] in
                    self?.emitMetrics(isEndEvent: true)
                }
            }
        }

        func detach() {
            let nc = NotificationCenter.default
            if let boundsObserver { nc.removeObserver(boundsObserver) }
            if let liveStartObserver { nc.removeObserver(liveStartObserver) }
            if let liveEndObserver { nc.removeObserver(liveEndObserver) }
            boundsObserver = nil
            liveStartObserver = nil
            liveEndObserver = nil
            observedScrollView = nil
        }

        private func computeMetrics() -> ChatScrollMetrics? {
            guard let scrollView = observedScrollView,
                  let docView = scrollView.documentView else {
                return nil
            }
            let docBounds = docView.bounds
            let visibleRect = scrollView.contentView.documentVisibleRect
            let distTop: CGFloat
            let distBottom: CGFloat
            if docView.isFlipped {
                distTop = max(0, visibleRect.minY - docBounds.minY)
                distBottom = max(0, docBounds.maxY - visibleRect.maxY)
            } else {
                distBottom = max(0, visibleRect.minY - docBounds.minY)
                distTop = max(0, docBounds.maxY - visibleRect.maxY)
            }
            let movingUpward = distBottom > lastDistanceFromBottom + 1.5
            lastDistanceFromBottom = distBottom
            return ChatScrollMetrics(
                distanceFromTop: distTop,
                distanceFromBottom: distBottom,
                contentHeight: docBounds.height,
                viewportHeight: visibleRect.height,
                isScrollingUpward: movingUpward
            )
        }

        private func emitMetrics(isEndEvent: Bool) {
            guard let metrics = computeMetrics() else { return }
            onMetricsChange(metrics)
            if isEndEvent {
                onUserLiveScrollEnd(metrics)
            }
        }
    }
}
