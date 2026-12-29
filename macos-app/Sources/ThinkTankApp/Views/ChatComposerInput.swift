import AppKit
import SwiftUI
import UniformTypeIdentifiers

protocol AttachmentPasteboardReadable {
    func canReadObject(forClasses classArray: [AnyClass], options: [NSPasteboard.ReadingOptionKey: Any]?) -> Bool
    func readObjects(forClasses classArray: [AnyClass], options: [NSPasteboard.ReadingOptionKey: Any]?) -> [Any]?
    func propertyList(forType dataType: NSPasteboard.PasteboardType) -> Any?
    func availableType(from types: [NSPasteboard.PasteboardType]) -> NSPasteboard.PasteboardType?
    func data(forType dataType: NSPasteboard.PasteboardType) -> Data?
}

extension NSPasteboard: AttachmentPasteboardReadable {}

enum DroppedAttachment: Sendable {
    case fileURL(URL, deleteAfterUpload: Bool = false)
    case data(Data, fileName: String, mimeType: String)
}

enum AttachmentDropSupport {
    static let supportedUTTypes: [UTType] = [
        .fileURL,
        .image,
        .png,
        .jpeg,
        .webP,
        .gif,
        .heic,
        .tiff,
        .pdf
    ]

    static let directBinaryPasteboardTypes: [(NSPasteboard.PasteboardType, String, String)] = [
        (.png, "image/png", "png"),
        (NSPasteboard.PasteboardType(UTType.jpeg.identifier), "image/jpeg", "jpg"),
        (NSPasteboard.PasteboardType(UTType.webP.identifier), "image/webp", "webp"),
        (NSPasteboard.PasteboardType(UTType.gif.identifier), "image/gif", "gif"),
        (NSPasteboard.PasteboardType(UTType.heic.identifier), "image/heic", "heic"),
        (.pdf, "application/pdf", "pdf"),
        (.tiff, "image/tiff", "tiff")
    ]

    static let legacyFilenamesPasteboardType = NSPasteboard.PasteboardType("NSFilenamesPboardType")

    static var draggedPasteboardTypes: [NSPasteboard.PasteboardType] {
        var types: [NSPasteboard.PasteboardType] = [.fileURL, legacyFilenamesPasteboardType]
        types.append(contentsOf: NSFilePromiseReceiver.readableDraggedTypes.map { NSPasteboard.PasteboardType($0) })
        types.append(contentsOf: directBinaryPasteboardTypes.map(\.0))
        return types
    }

    static func resolveFileURL(_ url: URL) -> URL {
        if let pathURL = (url as NSURL).filePathURL {
            return pathURL.standardizedFileURL
        }
        return url.standardizedFileURL
    }

    static func canHandle(pasteboard: any AttachmentPasteboardReadable) -> Bool {
        if pasteboard.canReadObject(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) {
            return true
        }
        if let paths = pasteboard.propertyList(forType: legacyFilenamesPasteboardType) as? [String], !paths.isEmpty {
            return true
        }
        if pasteboard.canReadObject(forClasses: [NSFilePromiseReceiver.self], options: nil) {
            return true
        }
        let binaryTypes = directBinaryPasteboardTypes.map(\.0)
        return pasteboard.availableType(from: binaryTypes) != nil
    }

    static func canHandle(providers: [NSItemProvider]) -> Bool {
        providers.contains { provider in
            supportedUTTypes.contains { utType in
                provider.hasItemConformingToTypeIdentifier(utType.identifier)
            }
        }
    }

    @MainActor
    static func extract(
        from pasteboard: any AttachmentPasteboardReadable,
        onComplete: @escaping @MainActor ([DroppedAttachment]) -> Void
    ) -> Bool {
        // 1. Local file URLs (Finder, Desktop, IDE, etc.)
        if let urls = pasteboard.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL],
           !urls.isEmpty {
            let items = urls.map { DroppedAttachment.fileURL(resolveFileURL($0), deleteAfterUpload: false) }
            onComplete(items)
            return true
        }

        // 1b. Legacy NSFilenamesPboardType (older Cocoa / Electron apps)
        if let paths = pasteboard.propertyList(forType: legacyFilenamesPasteboardType) as? [String],
           !paths.isEmpty {
            let items = paths.map { DroppedAttachment.fileURL(resolveFileURL(URL(fileURLWithPath: $0)), deleteAfterUpload: false) }
            onComplete(items)
            return true
        }

        // 2. File promises (Photos, Mail, Safari promised downloads, etc.)
        if let receivers = pasteboard.readObjects(forClasses: [NSFilePromiseReceiver.self], options: nil) as? [NSFilePromiseReceiver],
           !receivers.isEmpty {
            let destinationDir = FileManager.default.temporaryDirectory
                .appendingPathComponent("ThinkTankDrops-\(UUID().uuidString)", isDirectory: true)
            try? FileManager.default.createDirectory(at: destinationDir, withIntermediateDirectories: true)

            let queue = OperationQueue()
            queue.name = "com.a2athinktank.filepromise"
            queue.qualityOfService = .userInitiated

            let collector = DropBatchCollector(expectedCount: receivers.count) { items in
                onComplete(items)
            }

            for (index, receiver) in receivers.enumerated() {
                receiver.receivePromisedFiles(atDestination: destinationDir, options: [:], operationQueue: queue) { fileURL, error in
                    let resolved: URL? = (error == nil) ? resolveFileURL(fileURL) : nil
                    Task { @MainActor in
                        if let resolved {
                            collector.finish(index: index, item: .fileURL(resolved, deleteAfterUpload: true))
                        } else {
                            collector.finish(index: index, item: nil)
                        }
                    }
                }
            }
            return true
        }

        // 3. Direct image / PDF bytes (browser images, screenshots, Preview, etc.)
        if let direct = extractDirectBinary(from: pasteboard) {
            onComplete([direct])
            return true
        }

        return false
    }

    @MainActor
    static func loadProviders(
        _ providers: [NSItemProvider],
        onComplete: @escaping @MainActor ([DroppedAttachment]) -> Void
    ) -> Bool {
        let validProviders = providers.filter { provider in
            supportedUTTypes.contains { provider.hasItemConformingToTypeIdentifier($0.identifier) }
        }
        guard !validProviders.isEmpty else { return false }

        let collector = DropBatchCollector(expectedCount: validProviders.count) { items in
            onComplete(items)
        }

        for (index, provider) in validProviders.enumerated() {
            let suggestedName = provider.suggestedName

            if provider.hasItemConformingToTypeIdentifier(UTType.fileURL.identifier) {
                provider.loadItem(forTypeIdentifier: UTType.fileURL.identifier, options: nil) { item, _ in
                    let extractedURL = Self.extractFileURL(from: item)
                    Task { @MainActor in
                        if let extractedURL {
                            collector.finish(index: index, item: .fileURL(extractedURL, deleteAfterUpload: false))
                        } else {
                            collector.finish(index: index, item: nil)
                        }
                    }
                }
            } else if provider.hasItemConformingToTypeIdentifier(UTType.pdf.identifier) {
                provider.loadDataRepresentation(forTypeIdentifier: UTType.pdf.identifier) { data, _ in
                    Task { @MainActor in
                        if let data, !data.isEmpty {
                            let name = Self.makeFileName(suggestedName: suggestedName, prefix: "document", ext: "pdf")
                            collector.finish(index: index, item: .data(data, fileName: name, mimeType: "application/pdf"))
                        } else {
                            collector.finish(index: index, item: nil)
                        }
                    }
                }
            } else if let matchedImage = Self.preferredImageUTType(for: provider) {
                provider.loadDataRepresentation(forTypeIdentifier: matchedImage.utType.identifier) { data, _ in
                    let converted = data.flatMap { Self.normalizeImageData($0, mimeType: matchedImage.mimeType, ext: matchedImage.ext, suggestedName: suggestedName) }
                    Task { @MainActor in
                        collector.finish(index: index, item: converted)
                    }
                }
            } else if provider.hasItemConformingToTypeIdentifier(UTType.image.identifier) {
                provider.loadFileRepresentation(forTypeIdentifier: UTType.image.identifier) { tempURL, _ in
                    let copiedURL = tempURL.flatMap { Self.copyTempFile($0, suggestedName: suggestedName) }
                    Task { @MainActor in
                        if let copiedURL {
                            collector.finish(index: index, item: .fileURL(copiedURL, deleteAfterUpload: true))
                        } else {
                            collector.finish(index: index, item: nil)
                        }
                    }
                }
            } else {
                collector.finish(index: index, item: nil)
            }
        }

        return true
    }

    private static func extractDirectBinary(from pasteboard: any AttachmentPasteboardReadable) -> DroppedAttachment? {
        for (pbType, mimeType, ext) in directBinaryPasteboardTypes {
            guard let data = pasteboard.data(forType: pbType), !data.isEmpty else { continue }
            if mimeType == "application/pdf" {
                let name = makeFileName(suggestedName: nil, prefix: "document", ext: "pdf")
                return .data(data, fileName: name, mimeType: mimeType)
            }
            if let normalized = normalizeImageData(data, mimeType: mimeType, ext: ext, suggestedName: nil) {
                return normalized
            }
        }
        return nil
    }

    private static func preferredImageUTType(for provider: NSItemProvider) -> (utType: UTType, mimeType: String, ext: String)? {
        let candidates: [(UTType, String, String)] = [
            (.png, "image/png", "png"),
            (.jpeg, "image/jpeg", "jpg"),
            (.webP, "image/webp", "webp"),
            (.gif, "image/gif", "gif"),
            (.heic, "image/heic", "heic"),
            (.tiff, "image/tiff", "tiff")
        ]
        for candidate in candidates {
            if provider.hasItemConformingToTypeIdentifier(candidate.0.identifier) {
                return candidate
            }
        }
        return nil
    }

    nonisolated private static func normalizeImageData(
        _ data: Data,
        mimeType: String,
        ext: String,
        suggestedName: String?
    ) -> DroppedAttachment? {
        guard !data.isEmpty else { return nil }
        if mimeType == "image/tiff" {
            if let rep = NSBitmapImageRep(data: data),
               let pngData = rep.representation(using: .png, properties: [:]) {
                let name = makeFileName(suggestedName: suggestedName, prefix: "image", ext: "png")
                return .data(pngData, fileName: name, mimeType: "image/png")
            }
        }
        let name = makeFileName(suggestedName: suggestedName, prefix: "image", ext: ext)
        return .data(data, fileName: name, mimeType: mimeType)
    }

    nonisolated private static func extractFileURL(from item: NSSecureCoding?) -> URL? {
        var rawURL: URL?
        if let url = item as? URL {
            rawURL = url
        } else if let nsURL = item as? NSURL {
            rawURL = nsURL as URL
        } else if let data = item as? Data {
            rawURL = URL(dataRepresentation: data, relativeTo: nil)
                ?? String(data: data, encoding: .utf8).flatMap { URL(string: $0.trimmingCharacters(in: .whitespacesAndNewlines)) }
        } else if let str = item as? String {
            rawURL = URL(string: str.trimmingCharacters(in: .whitespacesAndNewlines))
        }
        guard let url = rawURL, url.isFileURL else { return nil }
        return resolveFileURL(url)
    }

    nonisolated private static func copyTempFile(_ tempURL: URL, suggestedName: String?) -> URL? {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("ThinkTankDrops-\(UUID().uuidString)", isDirectory: true)
        do {
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            let ext = tempURL.pathExtension.isEmpty ? "png" : tempURL.pathExtension
            let baseName = makeFileName(suggestedName: suggestedName, prefix: "image", ext: ext)
            let dest = dir.appendingPathComponent(baseName)
            try FileManager.default.copyItem(at: tempURL, to: dest)
            return dest
        } catch {
            return nil
        }
    }

    nonisolated private static func makeFileName(suggestedName: String?, prefix: String, ext: String) -> String {
        let cleanSuggested = (suggestedName ?? "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: ":", with: "_")
        if !cleanSuggested.isEmpty {
            let ns = cleanSuggested as NSString
            if ns.pathExtension.isEmpty {
                return "\(cleanSuggested).\(ext)"
            }
            return cleanSuggested
        }
        let formatter = DateFormatter()
        formatter.dateFormat = "yyyyMMdd-HHmmss"
        let stamp = formatter.string(from: Date())
        return "\(prefix)-\(stamp).\(ext)"
    }
}

@MainActor
private final class DropBatchCollector {
    private var remaining: Int
    private var results: [Int: DroppedAttachment] = [:]
    private let onComplete: @MainActor ([DroppedAttachment]) -> Void

    init(expectedCount: Int, onComplete: @escaping @MainActor ([DroppedAttachment]) -> Void) {
        self.remaining = expectedCount
        self.onComplete = onComplete
    }

    func finish(index: Int, item: DroppedAttachment?) {
        if let item {
            results[index] = item
        }
        remaining -= 1
        if remaining <= 0 {
            let ordered = results.keys.sorted().compactMap { results[$0] }
            onComplete(ordered)
        }
    }
}

struct AttachmentDropDelegate: DropDelegate {
    @Binding var isTargeted: Bool
    let onDropAttachments: ([DroppedAttachment]) -> Void

    func validateDrop(info: DropInfo) -> Bool {
        let providers = info.itemProviders(for: AttachmentDropSupport.supportedUTTypes)
        return AttachmentDropSupport.canHandle(providers: providers)
    }

    func dropEntered(info: DropInfo) {
        if validateDrop(info: info) {
            isTargeted = true
        }
    }

    func dropUpdated(info: DropInfo) -> DropProposal? {
        validateDrop(info: info) ? DropProposal(operation: .copy) : DropProposal(operation: .forbidden)
    }

    func dropExited(info: DropInfo) {
        isTargeted = false
    }

    func performDrop(info: DropInfo) -> Bool {
        isTargeted = false
        let providers = info.itemProviders(for: AttachmentDropSupport.supportedUTTypes)
        return AttachmentDropSupport.loadProviders(providers) { items in
            guard !items.isEmpty else { return }
            onDropAttachments(items)
        }
    }
}

struct ChatComposerQuickActions {
    let canClearContext: Bool
    let activeBackgroundPreset: ChatBackgroundPreset
    let hasCustomBackground: Bool
    let onClearContext: @MainActor () -> Void
    let onSelectBackgroundPreset: @MainActor (ChatBackgroundPreset) -> Void
    let onPickBackgroundImage: @MainActor () -> Void
    let onOpenBackgroundSettings: @MainActor () -> Void
    let onResetBackground: @MainActor () -> Void
}

struct ChatComposerTextView: NSViewRepresentable {
    @Binding var text: String
    let placeholder: String
    @Binding var isDropTargeted: Bool
    @Binding var isFocused: Bool
    let quickActions: ChatComposerQuickActions?
    let onDropAttachments: ([DroppedAttachment]) -> Void
    let onSubmit: () -> Void

    private static let verticalInset: CGFloat = 7
    private static let horizontalInset: CGFloat = 4
    private static let minVisibleLines: CGFloat = 1
    private static let maxVisibleLines: CGFloat = 6

    func makeCoordinator() -> Coordinator {
        Coordinator(parent: self)
    }

    func makeNSView(context: Context) -> DropAwareScrollView {
        let scrollView = DropAwareScrollView()
        scrollView.drawsBackground = false
        scrollView.borderType = .noBorder
        scrollView.hasVerticalScroller = true
        scrollView.hasHorizontalScroller = false
        scrollView.autohidesScrollers = true
        scrollView.scrollerStyle = .overlay

        let textStorage = NSTextStorage()
        let layoutManager = NSLayoutManager()
        let textContainer = NSTextContainer(size: NSSize(width: 200, height: CGFloat.greatestFiniteMagnitude))
        textContainer.widthTracksTextView = true
        textContainer.lineFragmentPadding = 4
        layoutManager.addTextContainer(textContainer)
        textStorage.addLayoutManager(layoutManager)

        let textView = DropAwareTextView(frame: NSRect(x: 0, y: 0, width: 200, height: 32), textContainer: textContainer)
        textView.delegate = context.coordinator
        textView.drawsBackground = false
        textView.isEditable = true
        textView.isSelectable = true
        textView.isRichText = false
        textView.importsGraphics = false
        textView.allowsUndo = true
        textView.isAutomaticQuoteSubstitutionEnabled = false
        textView.isAutomaticDashSubstitutionEnabled = false
        textView.font = NSFont.systemFont(ofSize: NSFont.systemFontSize)
        textView.textColor = NSColor.labelColor
        textView.insertionPointColor = NSColor.controlAccentColor
        textView.textContainerInset = NSSize(width: Self.horizontalInset, height: Self.verticalInset)
        textView.isHorizontallyResizable = false
        textView.isVerticallyResizable = true
        textView.autoresizingMask = [.width]
        textView.minSize = NSSize(width: 0, height: 28)
        textView.maxSize = NSSize(width: CGFloat.greatestFiniteMagnitude, height: CGFloat.greatestFiniteMagnitude)
        textView.placeholderString = placeholder
        textView.string = text

        var draggedTypes = textView.registeredDraggedTypes
        for t in AttachmentDropSupport.draggedPasteboardTypes where !draggedTypes.contains(t) {
            draggedTypes.append(t)
        }
        textView.registerForDraggedTypes(draggedTypes)

        let coordinator = context.coordinator
        textView.onDropTargetedChange = { [weak coordinator] targeted in
            coordinator?.updateTextViewDropTargeted(targeted)
        }
        textView.onDropAttachments = { [weak coordinator] items in
            coordinator?.handleDroppedAttachments(items)
        }
        textView.onFocusChange = { [weak coordinator] focused in
            coordinator?.updateFocused(focused)
        }
        textView.onUnmarkText = { [weak coordinator] in
            coordinator?.syncCommittedText()
        }
        textView.quickActions = quickActions

        scrollView.documentView = textView
        scrollView.composerTextView = textView
        scrollView.onDropTargetedChange = { [weak coordinator] targeted in
            coordinator?.updateScrollViewDropTargeted(targeted)
        }
        scrollView.onDropAttachments = { [weak coordinator] items in
            coordinator?.handleDroppedAttachments(items)
        }
        scrollView.registerForDraggedTypes(AttachmentDropSupport.draggedPasteboardTypes)

        context.coordinator.scrollView = scrollView
        context.coordinator.textView = textView
        return scrollView
    }

    func updateNSView(_ nsView: DropAwareScrollView, context: Context) {
        context.coordinator.parent = self
        guard let textView = nsView.composerTextView else { return }

        if textView.placeholderString != placeholder {
            textView.placeholderString = placeholder
        }
        textView.quickActions = quickActions

        if !textView.hasMarkedText() && textView.string != text {
            textView.string = text
            textView.font = NSFont.systemFont(ofSize: NSFont.systemFontSize)
            textView.textColor = NSColor.labelColor
            let endPos = (text as NSString).length
            textView.setSelectedRange(NSRange(location: endPos, length: 0))
            if text.isEmpty {
                textView.setFrameSize(NSSize(width: max(1, nsView.contentSize.width), height: max(28, nsView.contentSize.height)))
            }
            textView.scrollRangeToVisible(NSRange(location: endPos, length: 0))
            textView.needsDisplay = true
            nsView.invalidateIntrinsicContentSize()
        }

        nsView.syncDocumentViewGeometry()
    }

    func sizeThatFits(_ proposal: ProposedViewSize, nsView: DropAwareScrollView, context: Context) -> CGSize? {
        guard let textView = nsView.composerTextView else {
            return nil
        }

        let font = textView.font ?? NSFont.systemFont(ofSize: NSFont.systemFontSize)
        let lineHeight = ceil(context.coordinator.defaultLineHeight(for: font))
        let verticalPadding = textView.textContainerInset.height * 2
        let minHeight = max(32, lineHeight * Self.minVisibleLines + verticalPadding)
        let maxHeight = lineHeight * Self.maxVisibleLines + verticalPadding
        let horizontalInset = textView.textContainerInset.width
        let lineFragmentPadding = textView.textContainer?.lineFragmentPadding ?? 4

        // Never mutate the live NSTextView's textContainer during SwiftUI layout probes
        // (SwiftUI frequently ends layout with a (0, 0) min-size probe, which would otherwise
        // shrink the live textContainer width to 40pt and break NSTextView hit-testing).
        if let proposedWidth = proposal.width {
            if proposedWidth <= 0 {
                return CGSize(width: 0, height: minHeight)
            }
            if !proposedWidth.isFinite {
                let fallbackWidth = max(200, nsView.bounds.width)
                let measured = context.coordinator.measureHeight(
                    text: textView.string,
                    font: font,
                    width: fallbackWidth,
                    horizontalInset: horizontalInset,
                    lineFragmentPadding: lineFragmentPadding,
                    verticalPadding: verticalPadding,
                    lineHeight: lineHeight,
                    minHeight: minHeight,
                    maxHeight: maxHeight
                )
                return CGSize(width: .infinity, height: measured)
            }
            let measured = context.coordinator.measureHeight(
                text: textView.string,
                font: font,
                width: proposedWidth,
                horizontalInset: horizontalInset,
                lineFragmentPadding: lineFragmentPadding,
                verticalPadding: verticalPadding,
                lineHeight: lineHeight,
                minHeight: minHeight,
                maxHeight: maxHeight
            )
            return CGSize(width: proposedWidth, height: measured)
        }

        let fallbackWidth = max(200, nsView.bounds.width)
        let measured = context.coordinator.measureHeight(
            text: textView.string,
            font: font,
            width: fallbackWidth,
            horizontalInset: horizontalInset,
            lineFragmentPadding: lineFragmentPadding,
            verticalPadding: verticalPadding,
            lineHeight: lineHeight,
            minHeight: minHeight,
            maxHeight: maxHeight
        )
        return CGSize(width: fallbackWidth, height: measured)
    }

    @MainActor
    final class Coordinator: NSObject, NSTextViewDelegate {
        var parent: ChatComposerTextView
        weak var scrollView: DropAwareScrollView?
        weak var textView: DropAwareTextView?
        private var isTextViewDropTargeted = false
        private var isScrollViewDropTargeted = false

        // Dedicated offscreen layout stack for side-effect-free height measurement
        private let measureStorage = NSTextStorage()
        private let measureLayoutManager = NSLayoutManager()
        private let measureContainer = NSTextContainer(size: NSSize(width: 200, height: CGFloat.greatestFiniteMagnitude))
        private var lastMeasureKey: String?
        private var lastMeasureHeight: CGFloat = 0

        init(parent: ChatComposerTextView) {
            self.parent = parent
            super.init()
            measureLayoutManager.addTextContainer(measureContainer)
            measureStorage.addLayoutManager(measureLayoutManager)
        }

        func defaultLineHeight(for font: NSFont) -> CGFloat {
            measureLayoutManager.defaultLineHeight(for: font)
        }

        func measureHeight(
            text: String,
            font: NSFont,
            width: CGFloat,
            horizontalInset: CGFloat,
            lineFragmentPadding: CGFloat,
            verticalPadding: CGFloat,
            lineHeight: CGFloat,
            minHeight: CGFloat,
            maxHeight: CGFloat
        ) -> CGFloat {
            if text.isEmpty {
                return minHeight
            }
            // Layout calls measureHeight repeatedly with identical inputs; memoize the last result.
            let key = "\(text.utf8.count)|\(text.hashValue)|\(width)|\(font.pointSize)|\(horizontalInset)|\(lineFragmentPadding)|\(verticalPadding)|\(lineHeight)|\(minHeight)|\(maxHeight)"
            if key == lastMeasureKey {
                return lastMeasureHeight
            }
            let containerWidth = max(40, width - horizontalInset * 2)
            measureContainer.lineFragmentPadding = lineFragmentPadding
            measureContainer.containerSize = NSSize(width: containerWidth, height: .greatestFiniteMagnitude)
            let attrs: [NSAttributedString.Key: Any] = [.font: font]
            measureStorage.setAttributedString(NSAttributedString(string: text, attributes: attrs))
            measureLayoutManager.ensureLayout(for: measureContainer)
            let usedHeight = ceil(measureLayoutManager.usedRect(for: measureContainer).height)
            let contentHeight = max(lineHeight, usedHeight) + verticalPadding
            let clamped = min(max(contentHeight, minHeight), maxHeight)
            lastMeasureKey = key
            lastMeasureHeight = clamped
            return clamped
        }

        func textDidChange(_ notification: Notification) {
            guard let textView = notification.object as? DropAwareTextView else { return }
            if !textView.hasMarkedText() && parent.text != textView.string {
                parent.text = textView.string
            }
            textView.needsDisplay = true
            scrollView?.invalidateIntrinsicContentSize()
            textView.scrollRangeToVisible(textView.selectedRange())
        }

        func syncCommittedText() {
            guard let textView, !textView.hasMarkedText() else { return }
            if parent.text != textView.string {
                parent.text = textView.string
            }
            scrollView?.invalidateIntrinsicContentSize()
        }

        func textView(_ textView: NSTextView, doCommandBy commandSelector: Selector) -> Bool {
            if commandSelector == #selector(NSResponder.insertNewline(_:)) {
                if textView.hasMarkedText() {
                    return false
                }
                let flags = NSApp.currentEvent?.modifierFlags.intersection(.deviceIndependentFlagsMask) ?? []
                if flags.contains(.shift) || flags.contains(.option) {
                    textView.insertNewlineIgnoringFieldEditor(nil)
                    return true
                }
                parent.onSubmit()
                return true
            }
            return false
        }

        func updateTextViewDropTargeted(_ targeted: Bool) {
            isTextViewDropTargeted = targeted
            syncCombinedDropTargeted()
        }

        func updateScrollViewDropTargeted(_ targeted: Bool) {
            isScrollViewDropTargeted = targeted
            syncCombinedDropTargeted()
        }

        private func syncCombinedDropTargeted() {
            let combined = isTextViewDropTargeted || isScrollViewDropTargeted
            if parent.isDropTargeted != combined {
                parent.isDropTargeted = combined
            }
        }

        func updateFocused(_ focused: Bool) {
            if parent.isFocused != focused {
                parent.isFocused = focused
            }
        }

        func handleDroppedAttachments(_ items: [DroppedAttachment]) {
            isTextViewDropTargeted = false
            isScrollViewDropTargeted = false
            syncCombinedDropTargeted()
            guard !items.isEmpty else { return }
            parent.onDropAttachments(items)
        }
    }
}

final class DropAwareScrollView: NSScrollView {
    weak var composerTextView: DropAwareTextView?
    var onDropTargetedChange: ((Bool) -> Void)?
    var onDropAttachments: (([DroppedAttachment]) -> Void)?

    override func layout() {
        super.layout()
        syncDocumentViewGeometry()
    }

    override func setFrameSize(_ newSize: NSSize) {
        super.setFrameSize(newSize)
        syncDocumentViewGeometry()
    }

    func syncDocumentViewGeometry() {
        guard let textView = composerTextView else { return }
        let targetWidth = contentSize.width
        let targetMinHeight = max(28, contentSize.height)
        guard targetWidth > 1 else { return }

        if abs(textView.minSize.width - targetWidth) > 0.5 || abs(textView.minSize.height - targetMinHeight) > 0.5 {
            textView.minSize = NSSize(width: targetWidth, height: targetMinHeight)
        }
        if abs(textView.maxSize.width - targetWidth) > 0.5 {
            textView.maxSize = NSSize(width: targetWidth, height: CGFloat.greatestFiniteMagnitude)
        }
        if abs(textView.frame.width - targetWidth) > 0.5 || textView.frame.height < targetMinHeight - 0.5 {
            let desiredHeight = max(targetMinHeight, textView.frame.height)
            textView.setFrameSize(NSSize(width: targetWidth, height: desiredHeight))
        }
        if let textContainer = textView.textContainer {
            let desiredContainerWidth = max(1, targetWidth - textView.textContainerInset.width * 2)
            if abs(textContainer.containerSize.width - desiredContainerWidth) > 0.5 {
                textContainer.containerSize = NSSize(width: desiredContainerWidth, height: CGFloat.greatestFiniteMagnitude)
                textView.layoutManager?.ensureLayout(for: textContainer)
            }
        }
    }

    override func mouseDown(with event: NSEvent) {
        if let textView = composerTextView {
            syncDocumentViewGeometry()
            if window?.firstResponder !== textView {
                window?.makeFirstResponder(textView)
            }
        }
        super.mouseDown(with: event)
    }

    override func draggingEntered(_ sender: any NSDraggingInfo) -> NSDragOperation {
        if AttachmentDropSupport.canHandle(pasteboard: sender.draggingPasteboard) {
            onDropTargetedChange?(true)
            return .copy
        }
        return []
    }

    override func draggingUpdated(_ sender: any NSDraggingInfo) -> NSDragOperation {
        if AttachmentDropSupport.canHandle(pasteboard: sender.draggingPasteboard) {
            return .copy
        }
        return []
    }

    override func draggingExited(_ sender: (any NSDraggingInfo)?) {
        onDropTargetedChange?(false)
    }

    override func draggingEnded(_ sender: any NSDraggingInfo) {
        onDropTargetedChange?(false)
    }

    override func prepareForDragOperation(_ sender: any NSDraggingInfo) -> Bool {
        AttachmentDropSupport.canHandle(pasteboard: sender.draggingPasteboard)
    }

    override func performDragOperation(_ sender: any NSDraggingInfo) -> Bool {
        onDropTargetedChange?(false)
        guard AttachmentDropSupport.canHandle(pasteboard: sender.draggingPasteboard) else {
            return false
        }
        let callback = onDropAttachments
        return AttachmentDropSupport.extract(from: sender.draggingPasteboard) { items in
            callback?(items)
        }
    }
}

final class DropAwareTextView: NSTextView {
    var placeholderString: String = "" {
        didSet {
            if oldValue != placeholderString {
                needsDisplay = true
            }
        }
    }

    var onDropTargetedChange: ((Bool) -> Void)?
    var onDropAttachments: (([DroppedAttachment]) -> Void)?
    var onFocusChange: ((Bool) -> Void)?
    var onUnmarkText: (() -> Void)?
    var quickActions: ChatComposerQuickActions?

    override func menu(for event: NSEvent) -> NSMenu? {
        let baseMenu = super.menu(for: event) ?? NSMenu()
        guard let actions = quickActions else { return baseMenu }

        if !baseMenu.items.isEmpty {
            baseMenu.addItem(NSMenuItem.separator())
        }

        let clearItem = NSMenuItem(
            title: "快速清理上下文记录…",
            action: #selector(handleQuickClearContext(_:)),
            keyEquivalent: ""
        )
        clearItem.target = self
        clearItem.isEnabled = actions.canClearContext
        clearItem.image = NSImage(systemSymbolName: "trash", accessibilityDescription: nil)
        baseMenu.addItem(clearItem)

        let bgMenuItem = NSMenuItem(title: "更改聊天背景", action: nil, keyEquivalent: "")
        bgMenuItem.image = NSImage(systemSymbolName: "photo.artframe", accessibilityDescription: nil)
        let bgSubmenu = NSMenu(title: "更改聊天背景")

        for preset in ChatBackgroundPreset.builtInPresets {
            let item = NSMenuItem(
                title: preset.displayName,
                action: #selector(handleSelectBackgroundPreset(_:)),
                keyEquivalent: ""
            )
            item.target = self
            item.representedObject = preset.rawValue
            item.state = actions.activeBackgroundPreset == preset ? .on : .off
            item.image = NSImage(systemSymbolName: preset.symbolName, accessibilityDescription: nil)
            bgSubmenu.addItem(item)
        }

        bgSubmenu.addItem(NSMenuItem.separator())

        let pickImgItem = NSMenuItem(
            title: "选择本地背景图片…",
            action: #selector(handlePickBackgroundImage(_:)),
            keyEquivalent: ""
        )
        pickImgItem.target = self
        pickImgItem.image = NSImage(systemSymbolName: "photo.on.rectangle.angled", accessibilityDescription: nil)
        bgSubmenu.addItem(pickImgItem)

        let moreBgItem = NSMenuItem(
            title: "自定义聊天背景…",
            action: #selector(handleOpenBackgroundSettings(_:)),
            keyEquivalent: ""
        )
        moreBgItem.target = self
        moreBgItem.image = NSImage(systemSymbolName: "slider.horizontal.3", accessibilityDescription: nil)
        bgSubmenu.addItem(moreBgItem)

        if actions.hasCustomBackground {
            bgSubmenu.addItem(NSMenuItem.separator())
            let resetItem = NSMenuItem(
                title: "恢复默认背景",
                action: #selector(handleResetBackground(_:)),
                keyEquivalent: ""
            )
            resetItem.target = self
            resetItem.image = NSImage(systemSymbolName: "arrow.counterclockwise", accessibilityDescription: nil)
            bgSubmenu.addItem(resetItem)
        }

        bgMenuItem.submenu = bgSubmenu
        baseMenu.addItem(bgMenuItem)
        return baseMenu
    }

    @objc private func handleQuickClearContext(_ sender: Any?) {
        quickActions?.onClearContext()
    }

    @objc private func handleSelectBackgroundPreset(_ sender: NSMenuItem) {
        guard let raw = sender.representedObject as? String,
              let preset = ChatBackgroundPreset(rawValue: raw) else { return }
        quickActions?.onSelectBackgroundPreset(preset)
    }

    @objc private func handlePickBackgroundImage(_ sender: Any?) {
        quickActions?.onPickBackgroundImage()
    }

    @objc private func handleOpenBackgroundSettings(_ sender: Any?) {
        quickActions?.onOpenBackgroundSettings()
    }

    @objc private func handleResetBackground(_ sender: Any?) {
        quickActions?.onResetBackground()
    }

    override func mouseDown(with event: NSEvent) {
        if window?.firstResponder !== self {
            window?.makeFirstResponder(self)
        }
        super.mouseDown(with: event)
    }

    override func becomeFirstResponder() -> Bool {
        let ok = super.becomeFirstResponder()
        if ok {
            Task { @MainActor [weak self] in
                self?.onFocusChange?(true)
            }
        }
        return ok
    }

    override func resignFirstResponder() -> Bool {
        let ok = super.resignFirstResponder()
        if ok {
            Task { @MainActor [weak self] in
                self?.onFocusChange?(false)
            }
        }
        return ok
    }

    override func setMarkedText(_ string: Any, selectedRange: NSRange, replacementRange: NSRange) {
        super.setMarkedText(string, selectedRange: selectedRange, replacementRange: replacementRange)
        needsDisplay = true
    }

    override func unmarkText() {
        super.unmarkText()
        needsDisplay = true
        onUnmarkText?()
    }

    override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        if string.isEmpty && !hasMarkedText() && !placeholderString.isEmpty {
            let attrs: [NSAttributedString.Key: Any] = [
                .font: font ?? NSFont.systemFont(ofSize: NSFont.systemFontSize),
                .foregroundColor: NSColor.placeholderTextColor
            ]
            let linePadding = textContainer?.lineFragmentPadding ?? 0
            let x = textContainerInset.width + linePadding
            let y = textContainerInset.height
            let rect = NSRect(
                x: x,
                y: y,
                width: max(0, bounds.width - x * 2),
                height: max(0, bounds.height - y * 2)
            )
            (placeholderString as NSString).draw(in: rect, withAttributes: attrs)
        }
    }

    override func draggingEntered(_ sender: any NSDraggingInfo) -> NSDragOperation {
        if AttachmentDropSupport.canHandle(pasteboard: sender.draggingPasteboard) {
            onDropTargetedChange?(true)
            return .copy
        }
        return super.draggingEntered(sender)
    }

    override func draggingUpdated(_ sender: any NSDraggingInfo) -> NSDragOperation {
        if AttachmentDropSupport.canHandle(pasteboard: sender.draggingPasteboard) {
            return .copy
        }
        return super.draggingUpdated(sender)
    }

    override func draggingExited(_ sender: (any NSDraggingInfo)?) {
        onDropTargetedChange?(false)
        super.draggingExited(sender)
    }

    override func draggingEnded(_ sender: any NSDraggingInfo) {
        onDropTargetedChange?(false)
    }

    override func prepareForDragOperation(_ sender: any NSDraggingInfo) -> Bool {
        if AttachmentDropSupport.canHandle(pasteboard: sender.draggingPasteboard) {
            return true
        }
        return super.prepareForDragOperation(sender)
    }

    override func performDragOperation(_ sender: any NSDraggingInfo) -> Bool {
        onDropTargetedChange?(false)
        if AttachmentDropSupport.canHandle(pasteboard: sender.draggingPasteboard) {
            let callback = onDropAttachments
            return AttachmentDropSupport.extract(from: sender.draggingPasteboard) { items in
                callback?(items)
            }
        }
        return super.performDragOperation(sender)
    }

    override func concludeDragOperation(_ sender: (any NSDraggingInfo)?) {
        onDropTargetedChange?(false)
        if let sender, AttachmentDropSupport.canHandle(pasteboard: sender.draggingPasteboard) {
            return
        }
        super.concludeDragOperation(sender)
    }

    override func wantsPeriodicDraggingUpdates() -> Bool {
        false
    }
}
