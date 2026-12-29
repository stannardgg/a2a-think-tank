import AppKit
import Foundation
import SwiftUI

enum ChatBackgroundPreset: String, CaseIterable, Identifiable, Codable, Sendable {
    case systemDefault
    case warmPaper
    case mistBlue
    case sageGreen
    case lavenderHaze
    case dotGrid
    case auroraGradient
    case customColor
    case customImage

    var id: String { rawValue }

    static let builtInPresets: [ChatBackgroundPreset] = [
        .systemDefault,
        .warmPaper,
        .mistBlue,
        .sageGreen,
        .lavenderHaze,
        .dotGrid,
        .auroraGradient
    ]

    var displayName: String {
        switch self {
        case .systemDefault: return "默认简洁"
        case .warmPaper: return "暖纸护眼"
        case .mistBlue: return "雾霭微蓝"
        case .sageGreen: return "松雾浅绿"
        case .lavenderHaze: return "暮色淡紫"
        case .dotGrid: return "极简点阵"
        case .auroraGradient: return "极光渐变"
        case .customColor: return "自定义纯色"
        case .customImage: return "自定义图片"
        }
    }

    var symbolName: String {
        switch self {
        case .systemDefault: return "rectangle"
        case .warmPaper: return "sun.haze.fill"
        case .mistBlue: return "cloud.fill"
        case .sageGreen: return "leaf.fill"
        case .lavenderHaze: return "sparkles"
        case .dotGrid: return "circle.grid.3x3.fill"
        case .auroraGradient: return "rainbow"
        case .customColor: return "paintpalette.fill"
        case .customImage: return "photo.fill"
        }
    }
}

struct ChatBackgroundConfig: Codable, Equatable, Sendable {
    var preset: ChatBackgroundPreset
    var customHexColor: String?
    var customImageFileName: String?
    /// For custom images: adaptive white/black veil opacity (0.0...0.85) to guarantee text legibility.
    /// For custom colors: tint opacity (0.08...0.65) over base window background.
    var overlayOpacity: Double
    /// For custom images: Gaussian blur radius (0...20).
    var blurRadius: Double

    static let `default` = ChatBackgroundConfig(
        preset: .systemDefault,
        customHexColor: nil,
        customImageFileName: nil,
        overlayOpacity: 0.35,
        blurRadius: 0
    )

    var isCustomSurface: Bool {
        preset != .systemDefault
    }

    var usesFrostedBubbles: Bool {
        preset == .customImage || preset == .auroraGradient
    }

    var displayLabel: String {
        preset.displayName
    }
}

struct ChatBackgroundPreferences: Codable, Equatable, Sendable {
    var globalDefault: ChatBackgroundConfig = .default
    var perConversation: [String: ChatBackgroundConfig] = [:]
}

@MainActor
final class ChatBackgroundStore: ObservableObject {
    static let storageKey = "ThinkTank.ChatBackgroundPreferences.v1"

    @Published private(set) var preferences: ChatBackgroundPreferences
    private let imageCache = NSCache<NSString, NSImage>()
    private let backgroundsDir: URL
    private var deferredPersistTask: Task<Void, Never>?

    init() {
        let appSupport = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
            ?? FileManager.default.temporaryDirectory
        self.backgroundsDir = appSupport
            .appendingPathComponent("ThinkTank", isDirectory: true)
            .appendingPathComponent("backgrounds", isDirectory: true)

        if let data = UserDefaults.standard.data(forKey: Self.storageKey),
           let decoded = try? JSONDecoder().decode(ChatBackgroundPreferences.self, from: data) {
            self.preferences = decoded
        } else {
            self.preferences = ChatBackgroundPreferences()
        }
        imageCache.countLimit = 12
    }

    func effectiveBackground(for conversationID: String?) -> ChatBackgroundConfig {
        if let conversationID, !conversationID.isEmpty,
           let override = preferences.perConversation[conversationID] {
            return override
        }
        return preferences.globalDefault
    }

    func hasConversationOverride(for conversationID: String?) -> Bool {
        guard let conversationID, !conversationID.isEmpty else { return false }
        return preferences.perConversation[conversationID] != nil
    }

    func setPreset(_ preset: ChatBackgroundPreset, for conversationID: String?, applyGlobally: Bool = false) {
        var config = effectiveBackground(for: conversationID)
        config.preset = preset
        if preset == .customColor && (config.customHexColor ?? "").isEmpty {
            config.customHexColor = "#3B82F6"
            config.overlayOpacity = 0.14
        }
        setBackground(config, for: conversationID, applyGlobally: applyGlobally)
    }

    func setBackground(_ config: ChatBackgroundConfig, for conversationID: String?, applyGlobally: Bool) {
        var next = preferences
        if applyGlobally || conversationID == nil || conversationID?.isEmpty == true {
            next.globalDefault = config
            if let convID = conversationID, !convID.isEmpty {
                next.perConversation.removeValue(forKey: convID)
            }
        } else if let convID = conversationID {
            next.perConversation[convID] = config
        }
        preferences = next
        persist()
        cleanupUnusedImages()
    }

    func resetBackground(for conversationID: String?, resetGlobal: Bool = false) {
        var next = preferences
        if resetGlobal {
            next.globalDefault = .default
            if let convID = conversationID, !convID.isEmpty {
                next.perConversation.removeValue(forKey: convID)
            }
        } else if let convID = conversationID, !convID.isEmpty {
            if next.perConversation[convID] != nil {
                next.perConversation.removeValue(forKey: convID)
            } else {
                next.globalDefault = .default
            }
        } else {
            next.globalDefault = .default
        }
        preferences = next
        persist()
        cleanupUnusedImages()
    }

    func removeConversationOverride(for conversationID: String) {
        guard preferences.perConversation[conversationID] != nil else { return }
        var next = preferences
        next.perConversation.removeValue(forKey: conversationID)
        preferences = next
        persist()
        cleanupUnusedImages()
    }

    @discardableResult
    func applyCustomImage(from sourceURL: URL, for conversationID: String?, applyGlobally: Bool = false) throws -> ChatBackgroundConfig {
        let accessing = sourceURL.startAccessingSecurityScopedResource()
        defer {
            if accessing { sourceURL.stopAccessingSecurityScopedResource() }
        }
        guard let loaded = NSImage(contentsOf: sourceURL) else {
            throw NSError(
                domain: "ThinkTankBackground",
                code: 400,
                userInfo: [NSLocalizedDescriptionKey: "无法读取所选图片文件，请选择常见的 PNG / JPG / WebP / HEIC 图片"]
            )
        }

        try FileManager.default.createDirectory(at: backgroundsDir, withIntermediateDirectories: true)
        let normalizedImage = Self.downscaleIfNeeded(loaded, maxDimension: 2560)
        let fileName = "bg-\(UUID().uuidString.prefix(12)).jpg"
        let destURL = backgroundsDir.appendingPathComponent(fileName)

        if let tiff = normalizedImage.tiffRepresentation,
           let rep = NSBitmapImageRep(data: tiff),
           let jpegData = rep.representation(using: .jpeg, properties: [.compressionFactor: 0.86]) {
            try jpegData.write(to: destURL, options: .atomic)
        } else {
            try Data(contentsOf: sourceURL).write(to: destURL, options: .atomic)
        }

        imageCache.setObject(normalizedImage, forKey: fileName as NSString)

        let existing = effectiveBackground(for: conversationID)
        let opacity = existing.preset == .customImage ? existing.overlayOpacity : 0.35
        let blur = existing.preset == .customImage ? existing.blurRadius : 0
        let config = ChatBackgroundConfig(
            preset: .customImage,
            customHexColor: existing.customHexColor,
            customImageFileName: fileName,
            overlayOpacity: opacity,
            blurRadius: blur
        )
        setBackground(config, for: conversationID, applyGlobally: applyGlobally)
        return config
    }

    func image(for fileName: String?) -> NSImage? {
        guard let fileName, !fileName.isEmpty else { return nil }
        if let cached = imageCache.object(forKey: fileName as NSString) {
            return cached
        }
        let url = backgroundsDir.appendingPathComponent(fileName)
        guard let loaded = NSImage(contentsOf: url) else { return nil }
        imageCache.setObject(loaded, forKey: fileName as NSString)
        return loaded
    }

    private func persist() {
        if let data = try? JSONEncoder().encode(preferences) {
            UserDefaults.standard.set(data, forKey: Self.storageKey)
        }
    }

    /// Updates the in-memory appearance immediately while debouncing UserDefaults writes and
    /// directory cleanup — used by continuous sliders so dragging doesn't thrash disk I/O.
    func updateBackgroundTransient(_ config: ChatBackgroundConfig, for conversationID: String?, applyGlobally: Bool) {
        var next = preferences
        if applyGlobally || conversationID == nil || conversationID?.isEmpty == true {
            next.globalDefault = config
            if let convID = conversationID, !convID.isEmpty {
                next.perConversation.removeValue(forKey: convID)
            }
        } else if let convID = conversationID {
            next.perConversation[convID] = config
        }
        preferences = next
        deferredPersistTask?.cancel()
        deferredPersistTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(180))
            guard !Task.isCancelled, let self else { return }
            self.persist()
            self.cleanupUnusedImages()
        }
    }

    private func cleanupUnusedImages() {
        var referenced = Set<String>()
        if let g = preferences.globalDefault.customImageFileName, !g.isEmpty {
            referenced.insert(g)
        }
        for cfg in preferences.perConversation.values {
            if let f = cfg.customImageFileName, !f.isEmpty {
                referenced.insert(f)
            }
        }
        let dir = backgroundsDir
        // Directory enumeration and file removal run off the main actor.
        Task.detached(priority: .utility) {
            guard let files = try? FileManager.default.contentsOfDirectory(
                at: dir,
                includingPropertiesForKeys: nil,
                options: [.skipsHiddenFiles]
            ) else {
                return
            }
            for file in files where !referenced.contains(file.lastPathComponent) {
                try? FileManager.default.removeItem(at: file)
            }
        }
    }

    private static func downscaleIfNeeded(_ image: NSImage, maxDimension: CGFloat) -> NSImage {
        let size = image.size
        guard size.width > 0, size.height > 0 else { return image }
        let longest = max(size.width, size.height)
        guard longest > maxDimension else { return image }

        let scale = maxDimension / longest
        let targetSize = NSSize(width: round(size.width * scale), height: round(size.height * scale))
        // Render into an offscreen bitmap rep instead of lockFocus() (which requires a window/main-thread focus stack).
        let pixelW = max(1, Int(targetSize.width))
        let pixelH = max(1, Int(targetSize.height))
        guard let rep = NSBitmapImageRep(
            bitmapDataPlanes: nil,
            pixelsWide: pixelW,
            pixelsHigh: pixelH,
            bitsPerSample: 8,
            samplesPerPixel: 4,
            hasAlpha: true,
            isPlanar: false,
            colorSpaceName: .deviceRGB,
            bytesPerRow: 0,
            bitsPerPixel: 0
        ) else {
            return image
        }
        rep.size = targetSize
        NSGraphicsContext.saveGraphicsState()
        if let ctx = NSGraphicsContext(bitmapImageRep: rep) {
            NSGraphicsContext.current = ctx
            ctx.imageInterpolation = .high
            image.draw(
                in: NSRect(origin: .zero, size: targetSize),
                from: NSRect(origin: .zero, size: size),
                operation: .copy,
                fraction: 1.0
            )
            ctx.flushGraphics()
        }
        NSGraphicsContext.restoreGraphicsState()
        let out = NSImage(size: targetSize)
        out.addRepresentation(rep)
        return out
    }
}

// MARK: - Hex Color Utilities

enum ChatColorCodec {
    static func color(fromHex hex: String?) -> Color {
        guard let ns = nsColor(fromHex: hex) else {
            return Color.accentColor
        }
        return Color(nsColor: ns)
    }

    static func nsColor(fromHex hex: String?) -> NSColor? {
        guard let raw = hex?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty else {
            return nil
        }
        let cleaned = raw.hasPrefix("#") ? String(raw.dropFirst()) : raw
        guard cleaned.count == 6, let value = UInt32(cleaned, radix: 16) else {
            return nil
        }
        let r = CGFloat((value >> 16) & 0xFF) / 255.0
        let g = CGFloat((value >> 8) & 0xFF) / 255.0
        let b = CGFloat(value & 0xFF) / 255.0
        return NSColor(srgbRed: r, green: g, blue: b, alpha: 1.0)
    }

    static func hexString(from color: Color) -> String {
        let ns = NSColor(color)
        guard let rgb = ns.usingColorSpace(.sRGB) else {
            return "#3B82F6"
        }
        let r = Int(round(min(max(rgb.redComponent, 0), 1) * 255))
        let g = Int(round(min(max(rgb.greenComponent, 0), 1) * 255))
        let b = Int(round(min(max(rgb.blueComponent, 0), 1) * 255))
        return String(format: "#%02X%02X%02X", r, g, b)
    }
}
