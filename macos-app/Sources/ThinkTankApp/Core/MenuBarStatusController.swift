import AppKit
import SwiftUI

/// Controls the macOS top menu bar (`NSStatusItem`) displaying live agent task progress,
/// brief completion status flashes, and a rich interactive task/notification popover.
@MainActor
final class MenuBarStatusController: NSObject, NSPopoverDelegate {
    private var statusItem: NSStatusItem?
    private var popover: NSPopover?
    private weak var vm: ThinkTankViewModel?
    private weak var sidecar: SidecarManager?
    private weak var wsClient: WebSocketClient?
    private var tickTask: Task<Void, Never>?
    private var spinnerStep: Int = 0
    private var isStarted: Bool = false

    func start(vm: ThinkTankViewModel, sidecar: SidecarManager, wsClient: WebSocketClient) {
        self.vm = vm
        self.sidecar = sidecar
        self.wsClient = wsClient
        vm.configureNotificationHooksIfNeeded()

        guard !isStarted else {
            syncVisibilityWithPreferences()
            refreshStatusItem()
            return
        }
        isStarted = true

        vm.onGlobalTaskProgressDidChange = { [weak self] in
            self?.refreshStatusItem()
        }
        vm.notificationService.onPreferencesChanged = { [weak self] _ in
            self?.syncVisibilityWithPreferences()
            self?.refreshStatusItem()
        }

        syncVisibilityWithPreferences()
        refreshStatusItem()
    }

    func stop() {
        tickTask?.cancel()
        tickTask = nil
        popover?.performClose(nil)
        popover = nil
        if let item = statusItem {
            NSStatusBar.system.removeStatusItem(item)
            statusItem = nil
        }
        isStarted = false
    }

    func activateMainWindow() {
        popover?.performClose(nil)
        NSApp.activate(ignoringOtherApps: true)
        var broughtAny = false
        for window in NSApp.windows where window.canBecomeMain && !(window is NSPanel) {
            window.deminiaturize(nil)
            window.makeKeyAndOrderFront(nil)
            broughtAny = true
            break
        }
        if !broughtAny, let first = NSApp.windows.first(where: { $0.canBecomeVisibleWithoutLogin }) {
            first.deminiaturize(nil)
            first.makeKeyAndOrderFront(nil)
            broughtAny = true
        }
        if !broughtAny {
            // All windows were closed: ask SwiftUI to reopen the main window scene.
            NotificationCenter.default.post(name: .thinkTankRequestOpenMainWindow, object: nil)
        }
    }

    private func syncVisibilityWithPreferences() {
        guard let vm else { return }
        let enabled = vm.notificationService.preferences.menuBarProgressEnabled
        if enabled {
            if statusItem == nil {
                installStatusItem()
            }
        } else {
            tickTask?.cancel()
            tickTask = nil
            popover?.performClose(nil)
            if let item = statusItem {
                NSStatusBar.system.removeStatusItem(item)
                statusItem = nil
            }
        }
    }

    private func installStatusItem() {
        let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        if let button = item.button {
            button.imagePosition = .imageLeading
            button.target = self
            button.action = #selector(togglePopover(_:))
            button.sendAction(on: [.leftMouseUp, .rightMouseUp])
        }
        statusItem = item
    }

    private func ensurePopover() {
        guard popover == nil, let vm, let sidecar, let wsClient else { return }
        let pop = NSPopover()
        pop.delegate = self
        pop.behavior = .transient
        pop.animates = true
        pop.contentSize = NSSize(width: 368, height: 420)
        pop.contentViewController = NSHostingController(
            rootView: MenuBarTaskPopoverView(
                vm: vm,
                sidecar: sidecar,
                wsClient: wsClient,
                notificationService: vm.notificationService,
                onActivateMainWindow: { [weak self] in
                    self?.activateMainWindow()
                },
                onJumpToConversation: { [weak self] convID, convType in
                    self?.popover?.performClose(nil)
                    self?.activateMainWindow()
                    self?.vm?.jumpToConversation(conversationID: convID, type: convType)
                }
            )
        )
        popover = pop
    }

    /// Destroys the popover (and its SwiftUI hosting view) once it closes so idle memory is reclaimed.
    @objc func popoverDidClose(_ notification: Notification) {
        popover?.contentViewController = nil
        popover = nil
    }

    @objc private func togglePopover(_ sender: Any?) {
        guard let button = statusItem?.button else { return }
        ensurePopover()
        guard let popover else { return }
        if popover.isShown {
            popover.performClose(sender)
        } else {
            popover.show(relativeTo: button.bounds, of: button, preferredEdge: .minY)
            popover.contentViewController?.view.window?.makeKey()
        }
    }

    func refreshStatusItem() {
        guard let vm, let button = statusItem?.button else { return }
        let snapshot = vm.globalTaskProgressSnapshot()

        if snapshot.isActive {
            ensureTickLoopRunning()
            renderActiveState(on: button, snapshot: snapshot)
        } else {
            stopTickLoop()
            if let flash = vm.latestCompletionFlash {
                renderCompletionFlashState(on: button, summary: flash)
            } else {
                renderIdleState(on: button)
            }
        }
    }

    private func ensureTickLoopRunning() {
        guard tickTask == nil else { return }
        tickTask = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(350))
                guard !Task.isCancelled, let self else { return }
                self.spinnerStep = (self.spinnerStep + 1) % 12
                self.refreshStatusItem()
            }
        }
    }

    private func stopTickLoop() {
        tickTask?.cancel()
        tickTask = nil
    }

    private func renderIdleState(on button: NSStatusBarButton) {
        let img = NSImage(systemSymbolName: "brain.head.profile", accessibilityDescription: "A2A Agents 智囊团")
        let cfg = NSImage.SymbolConfiguration(pointSize: 14, weight: .medium)
        let configured = img?.withSymbolConfiguration(cfg)
        configured?.isTemplate = true
        button.image = configured
        button.attributedTitle = NSAttributedString(string: "")
        button.toolTip = "A2A Agents 智囊团 · 当前空闲（点击查看任务进度与完成提示设置）"
    }

    private func renderCompletionFlashState(on button: NSStatusBarButton, summary: TaskCompletionSummary) {
        let symbol = summary.succeeded ? "checkmark.circle.fill" : "exclamationmark.triangle.fill"
        let img = NSImage(systemSymbolName: symbol, accessibilityDescription: summary.headlineTitle)
        let cfg = NSImage.SymbolConfiguration(pointSize: 13.5, weight: .semibold)
        let configured = img?.withSymbolConfiguration(cfg)
        configured?.isTemplate = true
        button.image = configured

        let durText = TaskDurationFormatter.finalString(seconds: summary.totalDurationSeconds)
        let label = summary.succeeded ? " 完成 · \(durText)" : " 异常 · \(durText)"
        button.attributedTitle = makeMenuBarTitle(label)
        button.toolTip = "\(summary.headlineTitle)\n\(summary.subtitleText)"
    }

    private func renderActiveState(on button: NSStatusBarButton, snapshot: GlobalTaskProgressSnapshot) {
        let now = Date()
        let elapsed = snapshot.earliestActiveStart.map { max(0, now.timeIntervalSince($0)) } ?? 0
        let compactTime = TaskDurationFormatter.menuBarCompactString(seconds: elapsed)
        let isAwaiting = snapshot.awaitingApprovalCount > 0

        let icon = drawProgressRingIcon(
            progress: snapshot.progressFraction,
            isAwaitingApproval: isAwaiting,
            spinnerStep: spinnerStep
        )
        button.image = icon

        let label: String
        if isAwaiting {
            label = " 待批(\(snapshot.awaitingApprovalCount)) · \(compactTime)"
        } else if snapshot.totalInActiveRounds > 1 {
            let pct = Int(((snapshot.progressFraction ?? 0) * 100).rounded())
            label = " \(snapshot.completedInActiveRounds)/\(snapshot.totalInActiveRounds) (\(pct)%) · \(compactTime)"
        } else {
            label = " 处理中 · \(compactTime)"
        }
        button.attributedTitle = makeMenuBarTitle(label)

        var lines: [String] = ["A2A Agents 智囊团 · 任务执行中"]
        for task in snapshot.activeTasks.prefix(6) {
            let tDur = TaskDurationFormatter.liveString(seconds: task.elapsedSeconds(at: now))
            let act = (task.currentActivity?.isEmpty == false) ? " · \(task.currentActivity!)" : ""
            lines.append("• \(task.agentName)（\(task.conversationTitle)）：\(tDur)\(act)")
        }
        button.toolTip = lines.joined(separator: "\n")
    }

    private func makeMenuBarTitle(_ text: String) -> NSAttributedString {
        let font = NSFont.monospacedDigitSystemFont(ofSize: 12, weight: .medium)
        return NSAttributedString(
            string: text,
            attributes: [
                .font: font,
                .baselineOffset: 0.2
            ]
        )
    }

    /// Draws an 18x18 Retina vector progress ring or animated activity arc for the macOS menu bar.
    private func drawProgressRingIcon(
        progress: Double?,
        isAwaitingApproval: Bool,
        spinnerStep: Int
    ) -> NSImage {
        let size = NSSize(width: 17, height: 17)
        let image = NSImage(size: size, flipped: false) { rect in
            let center = NSPoint(x: rect.midX, y: rect.midY)
            let radius: CGFloat = 6.2
            let lineWidth: CGFloat = 2.0

            // Subtle background track
            let track = NSBezierPath()
            track.appendArc(withCenter: center, radius: radius, startAngle: 0, endAngle: 360)
            track.lineWidth = lineWidth
            let strokeBase: NSColor = isAwaitingApproval ? .systemOrange : .labelColor
            strokeBase.withAlphaComponent(0.24).setStroke()
            track.stroke()

            let arc = NSBezierPath()
            arc.lineWidth = lineWidth
            arc.lineCapStyle = .round

            if let progress {
                // Determinate progress arc (clockwise from 12 o'clock) + minimum visible sweep so user sees active work.
                let visibleProgress = max(0.14, min(1.0, progress))
                let startDeg: CGFloat = 90
                let endDeg: CGFloat = 90 - CGFloat(visibleProgress) * 360
                arc.appendArc(withCenter: center, radius: radius, startAngle: startDeg, endAngle: endDeg, clockwise: true)
            } else {
                // Smooth rotating indeterminate arc for single-agent streaming.
                let startDeg = 90 - CGFloat(spinnerStep) * 30
                let endDeg = startDeg - 135
                arc.appendArc(withCenter: center, radius: radius, startAngle: startDeg, endAngle: endDeg, clockwise: true)
            }

            strokeBase.setStroke()
            arc.stroke()

            // Center attention dot when awaiting approval
            if isAwaitingApproval {
                let dotRect = NSRect(x: center.x - 2.1, y: center.y - 2.1, width: 4.2, height: 4.2)
                NSColor.systemOrange.setFill()
                NSBezierPath(ovalIn: dotRect).fill()
            }
            return true
        }
        // Keep template rendering in normal mode so it adapts natively to light/dark macOS menu bars;
        // preserve orange accent when awaiting user approval so it stands out immediately.
        image.isTemplate = !isAwaitingApproval
        return image
    }
}
