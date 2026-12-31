import AppKit
import SwiftUI
import ThinkTankLinkCore

// MARK: - Local File Inspection

struct LocalFileInspector: FileInspecting {
    func inspect(absolutePath: String) -> FileInspection {
        let fileManager = FileManager.default
        guard fileManager.fileExists(atPath: absolutePath) else {
            return FileInspection(exists: false)
        }
        let url = URL(fileURLWithPath: absolutePath)
        let keys: Set<URLResourceKey> = [
            .isDirectoryKey, .isPackageKey, .isApplicationKey, .isExecutableKey, .isSymbolicLinkKey
        ]
        let values = try? url.resourceValues(forKeys: keys)
        let isDirectory = values?.isDirectory ?? false
        let ext = (absolutePath as NSString).pathExtension.lowercased()
        let isPackage = values?.isPackage ?? (ext == "app" || ext == "xcodeproj")
        let isApplication = values?.isApplication ?? (ext == "app")
        let isExecutable = values?.isExecutable ?? fileManager.isExecutableFile(atPath: absolutePath)
        return FileInspection(
            exists: true,
            isDirectory: isDirectory,
            isPackage: isPackage,
            isApplication: isApplication,
            isExecutable: isExecutable
        )
    }
}

// MARK: - Toast Sink

@MainActor
struct LinkToastSink {
    let show: @MainActor (
        _ style: AppToast.Style,
        _ message: String,
        _ actionTitle: String?,
        _ durationSeconds: Double,
        _ onAction: (@MainActor () async -> Void)?
    ) -> Void

    nonisolated init(
        show: @escaping @MainActor (
            _ style: AppToast.Style,
            _ message: String,
            _ actionTitle: String?,
            _ durationSeconds: Double,
            _ onAction: (@MainActor () async -> Void)?
        ) -> Void
    ) {
        self.show = show
    }
}

private struct ConversationLinkToastSinkKey: EnvironmentKey {
    static let defaultValue = LinkToastSink { _, _, _, _, _ in }
}

extension EnvironmentValues {
    var conversationLinkToastSink: LinkToastSink {
        get { self[ConversationLinkToastSinkKey.self] }
        set { self[ConversationLinkToastSinkKey.self] = newValue }
    }
}

// MARK: - Router

@MainActor
final class ConversationLinkRouter {
    static let shared = ConversationLinkRouter()

    private let inspector = LocalFileInspector()
    private let homeDirectory = FileManager.default.homeDirectoryForCurrentUser.path

    private init() {}

    func handle(_ url: URL, toastSink: LinkToastSink) {
        let optionKeyHeld = NSEvent.modifierFlags.contains(.option)
        let decision = ConversationLinkPolicy.decide(
            url: url,
            optionKeyHeld: optionKeyHeld,
            homeDirectory: homeDirectory,
            inspector: inspector
        )
        execute(decision, toastSink: toastSink)
    }

    func openLocalFile(_ fileURL: URL, toastSink: LinkToastSink) {
        handle(fileURL, toastSink: toastSink)
    }

    // MARK: Decision execution

    private func execute(_ decision: LinkRouteDecision, toastSink: LinkToastSink) {
        switch decision {
        case .openInChrome(let url):
            openInChrome(url, toastSink: toastSink)

        case .openWithSystemDefault(let url):
            openWithSystemDefault(url, toastSink: toastSink)

        case .openDirectoryInFinder(let url):
            openDirectory(url, toastSink: toastSink)

        case .revealInFinder(let url):
            NSWorkspace.shared.activateFileViewerSelecting([url])

        case .revealInFinderWithSafetyNotice(let url, let message):
            NSWorkspace.shared.activateFileViewerSelecting([url])
            toastSink.show(.info, message, nil, 3.5, nil)

        case .blockedRelativePath(let rawPath, let message):
            toastSink.show(.warning, message, "复制路径", 4.5, {
                Self.copyToPasteboard(rawPath)
                toastSink.show(.success, "已复制路径", nil, 2.0, nil)
            })

        case .blockedUnsupportedScheme(_, let rawURL, let message):
            toastSink.show(.warning, message, "复制链接", 4.5, {
                Self.copyToPasteboard(rawURL)
                toastSink.show(.success, "已复制链接", nil, 2.0, nil)
            })

        case .notFound(let resolvedPath, let message):
            toastSink.show(.warning, message, "复制路径", 4.5, {
                Self.copyToPasteboard(resolvedPath)
                toastSink.show(.success, "已复制路径", nil, 2.0, nil)
            })
        }
    }

    private static func copyToPasteboard(_ string: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(string, forType: .string)
    }

    // MARK: Chrome

    private func chromeApplicationURL() -> URL? {
        if let appURL = NSWorkspace.shared.urlForApplication(withBundleIdentifier: "com.google.Chrome") {
            return appURL
        }
        let candidates = [
            "/Applications/Google Chrome.app",
            (homeDirectory as NSString).appendingPathComponent("Applications/Google Chrome.app")
        ]
        for path in candidates where FileManager.default.fileExists(atPath: path) {
            return URL(fileURLWithPath: path)
        }
        return nil
    }

    private func openInChrome(_ url: URL, toastSink: LinkToastSink) {
        guard let chromeURL = chromeApplicationURL() else {
            NSWorkspace.shared.open(url)
            toastSink.show(.info, "未检测到 Google Chrome，已使用系统默认浏览器打开", nil, 3.5, nil)
            return
        }
        let config = NSWorkspace.OpenConfiguration()
        config.activates = true
        NSWorkspace.shared.open([url], withApplicationAt: chromeURL, configuration: config) { _, error in
            guard error != nil else { return }
            Task { @MainActor in
                NSWorkspace.shared.open(url)
                toastSink.show(.warning, "Google Chrome 打开失败，已改用系统默认浏览器", nil, 3.5, nil)
            }
        }
    }

    // MARK: System default / Finder

    private func openWithSystemDefault(_ url: URL, toastSink: LinkToastSink) {
        guard url.isFileURL else {
            NSWorkspace.shared.open(url)
            return
        }
        let config = NSWorkspace.OpenConfiguration()
        config.activates = true
        NSWorkspace.shared.open(url, configuration: config) { _, error in
            guard error != nil else { return }
            Task { @MainActor in
                NSWorkspace.shared.activateFileViewerSelecting([url])
                toastSink.show(.info, "未找到默认打开方式，已在 Finder 中定位", nil, 3.5, nil)
            }
        }
    }

    private func openDirectory(_ url: URL, toastSink: LinkToastSink) {
        let config = NSWorkspace.OpenConfiguration()
        config.activates = true
        NSWorkspace.shared.open(url, configuration: config) { _, error in
            guard error != nil else { return }
            Task { @MainActor in
                NSWorkspace.shared.activateFileViewerSelecting([url])
                toastSink.show(.info, "无法在 Finder 中打开目录，已定位该目录", nil, 3.5, nil)
            }
        }
    }
}

// MARK: - Sheet-local Toast State

@MainActor
final class SheetToastState: ObservableObject {
    @Published var toast: AppToast?
    private var dismissTask: Task<Void, Never>?
    private var actionHandler: (@MainActor () async -> Void)?

    func show(
        style: AppToast.Style,
        message: String,
        actionTitle: String?,
        durationSeconds: Double,
        onAction: (@MainActor () async -> Void)?
    ) {
        dismissTask?.cancel()
        actionHandler = onAction
        let item = AppToast(style: style, message: message, undoTitle: actionTitle)
        toast = item
        dismissTask = Task { [weak self] in
            try? await Task.sleep(for: .seconds(durationSeconds))
            guard !Task.isCancelled, let self, self.toast?.id == item.id else { return }
            self.toast = nil
            self.actionHandler = nil
        }
    }

    func dismiss() {
        dismissTask?.cancel()
        toast = nil
        actionHandler = nil
    }

    func triggerAction() {
        guard let handler = actionHandler else { return }
        dismiss()
        Task {
            await handler()
        }
    }
}

// MARK: - View Modifier

private struct ConversationLinkHandlerModifier: ViewModifier {
    let vm: ThinkTankViewModel
    let hostSheetToastOverlay: Bool

    @StateObject private var sheetToast = SheetToastState()

    func body(content: Content) -> some View {
        let sink: LinkToastSink
        if hostSheetToastOverlay {
            sink = LinkToastSink { style, message, actionTitle, durationSeconds, onAction in
                sheetToast.show(
                    style: style,
                    message: message,
                    actionTitle: actionTitle,
                    durationSeconds: durationSeconds,
                    onAction: onAction
                )
            }
        } else {
            sink = LinkToastSink { style, message, actionTitle, durationSeconds, onAction in
                vm.showToast(
                    style: style,
                    message: message,
                    undoTitle: actionTitle,
                    durationSeconds: durationSeconds,
                    onUndo: onAction
                )
            }
        }

        return content
            .environment(\.openURL, OpenURLAction { url in
                ConversationLinkRouter.shared.handle(url, toastSink: sink)
                return .handled
            })
            .environment(\.conversationLinkToastSink, sink)
            .overlay(alignment: .bottom) {
                if hostSheetToastOverlay, let toast = sheetToast.toast {
                    GlobalToastOverlay(
                        toast: toast,
                        onUndo: { sheetToast.triggerAction() },
                        onDismiss: { sheetToast.dismiss() }
                    )
                    .padding(.bottom, 22)
                    .transition(.move(edge: .bottom).combined(with: .opacity))
                }
            }
            .animation(.spring(response: 0.3, dampingFraction: 0.86), value: sheetToast.toast)
    }
}

extension View {
    func conversationLinkHandler(
        vm: ThinkTankViewModel,
        hostSheetToastOverlay: Bool = false
    ) -> some View {
        modifier(ConversationLinkHandlerModifier(vm: vm, hostSheetToastOverlay: hostSheetToastOverlay))
    }
}
