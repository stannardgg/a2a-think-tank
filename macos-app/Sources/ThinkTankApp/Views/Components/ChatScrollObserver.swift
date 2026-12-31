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
    var attachedConversationID: String?

    /// Returns true if the document currently overflows the scroll viewport vertically, or nil if not attached/laid out yet.
    func contentOverflowsViewport() -> Bool? {
        guard let scrollView, let docView = scrollView.documentView else { return nil }
        let docHeight = docView.bounds.height
        let visibleHeight = scrollView.contentView.bounds.height
        guard docHeight > 1, visibleHeight > 1 else { return nil }
        return docHeight > visibleHeight + 2
    }

    /// Ensures `clipView` scroll origin stays strictly within valid document bounds and wakes up
    /// lazy scroll layout when switching from a tall conversation to a shorter one.
    func clampScrollOriginIfNeeded() {
        guard let scrollView, let docView = scrollView.documentView else { return }
        let clipView = scrollView.contentView
        let docBounds = docView.bounds
        let visibleHeight = clipView.bounds.height
        guard visibleHeight > 1 else { return }

        let currentY = clipView.bounds.origin.y
        let targetY: CGFloat
        if docBounds.height <= visibleHeight {
            targetY = docBounds.minY
        } else {
            let minY = docBounds.minY
            let maxY = docBounds.maxY - visibleHeight
            targetY = min(max(currentY, minY), maxY)
        }

        if abs(targetY - currentY) > 0.5 {
            clipView.scroll(to: NSPoint(x: clipView.bounds.origin.x, y: targetY))
            scrollView.reflectScrolledClipView(clipView)
        }
    }

    /// Restores a saved `distanceFromBottom` directly on the backing `NSScrollView` clipView.
    func restoreDistanceFromBottom(_ distanceFromBottom: CGFloat) {
        guard let scrollView, let docView = scrollView.documentView else { return }
        let clipView = scrollView.contentView
        let docBounds = docView.bounds
        let visibleHeight = clipView.bounds.height
        guard visibleHeight > 1 else { return }

        guard docBounds.height > visibleHeight else {
            if abs(clipView.bounds.origin.y - docBounds.minY) > 0.5 {
                clipView.scroll(to: NSPoint(x: clipView.bounds.origin.x, y: docBounds.minY))
            }
            scrollView.reflectScrolledClipView(clipView)
            return
        }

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

    /// Snapshot captured immediately before prepending older history rows so viewport stability
    /// can be preserved at pixel precision without relying solely on `ScrollViewProxy.scrollTo`.
    struct PrependAnchor: Sendable {
        let distanceFromBottom: CGFloat
        let contentHeight: CGFloat
    }

    func capturePrependAnchor() -> PrependAnchor? {
        guard let scrollView, let docView = scrollView.documentView else { return nil }
        let docBounds = docView.bounds
        guard docBounds.height > 1, let dist = currentDistanceFromBottom() else { return nil }
        return PrependAnchor(distanceFromBottom: dist, contentHeight: docBounds.height)
    }

    /// Restores the exact distance from bottom after prepending older messages.
    /// Returns true if the scroll view was attached and restoration ran (and whether height increased).
    @discardableResult
    func restorePrependAnchor(_ anchor: PrependAnchor) -> Bool {
        guard let scrollView, let docView = scrollView.documentView else { return false }
        let newHeight = docView.bounds.height
        restoreDistanceFromBottom(anchor.distanceFromBottom)
        return newHeight > anchor.contentHeight + 1
    }
}

/// Zero-size `NSViewRepresentable` placed inside a SwiftUI `ScrollView` to introspect its enclosing
/// `NSScrollView` on macOS. Provides pixel-accurate bottom/top proximity, instant user scroll-up detection
/// (eliminating scroll-fighting during agent streaming), and exact scroll offset restoration.
struct ChatScrollObserver: NSViewRepresentable {
    let conversationID: String
    let controller: ChatScrollController
    let onMetricsChange: (String, ChatScrollMetrics) -> Void
    let onUserLiveScrollStart: (String) -> Void
    let onUserLiveScrollEnd: (String, ChatScrollMetrics) -> Void

    func makeCoordinator() -> Coordinator {
        Coordinator(
            conversationID: conversationID,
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
        context.coordinator.conversationID = conversationID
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
        var conversationID: String
        var controller: ChatScrollController
        var onMetricsChange: (String, ChatScrollMetrics) -> Void
        var onUserLiveScrollStart: (String) -> Void
        var onUserLiveScrollEnd: (String, ChatScrollMetrics) -> Void

        private weak var observedScrollView: NSScrollView?
        private nonisolated(unsafe) var boundsObserver: NSObjectProtocol?
        private nonisolated(unsafe) var liveStartObserver: NSObjectProtocol?
        private nonisolated(unsafe) var liveEndObserver: NSObjectProtocol?
        private var lastDistanceFromBottom: CGFloat = 0

        init(
            conversationID: String,
            controller: ChatScrollController,
            onMetricsChange: @escaping (String, ChatScrollMetrics) -> Void,
            onUserLiveScrollStart: @escaping (String) -> Void,
            onUserLiveScrollEnd: @escaping (String, ChatScrollMetrics) -> Void
        ) {
            self.conversationID = conversationID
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
            controller.attachedConversationID = conversationID
            guard observedScrollView !== scrollView else { return }
            detach()
            observedScrollView = scrollView
            controller.scrollView = scrollView
            controller.attachedConversationID = conversationID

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
                    guard let self else { return }
                    self.onUserLiveScrollStart(self.conversationID)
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
            if let sv = observedScrollView, controller.scrollView === sv {
                controller.scrollView = nil
                controller.attachedConversationID = nil
            }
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
            onMetricsChange(conversationID, metrics)
            if isEndEvent {
                onUserLiveScrollEnd(conversationID, metrics)
            }
        }
    }
}
