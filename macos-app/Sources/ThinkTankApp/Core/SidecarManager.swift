import Darwin
import Foundation
import Security

@MainActor
final class SidecarManager: ObservableObject {
    enum State: Equatable {
        case stopped
        case starting
        case running(port: Int, health: String)
        case failed(String)
    }

    @Published private(set) var state: State = .stopped
    @Published private(set) var port: Int?
    @Published private(set) var authToken: String = ""

    private var process: Process?
    private var outputPipe: Pipe?

    func start() {
        if process?.isRunning == true { return }
        state = .starting

        guard let binaryURL = resolveServerBinary() else {
            state = .failed("未找到 thinktank-server 二进制，请先运行 scripts/build-app.sh 或编译 backend")
            return
        }

        let token = Self.generateAuthToken()
        self.authToken = token

        let proc = Process()
        proc.executableURL = binaryURL
        proc.arguments = ["--host", "127.0.0.1", "--port", "0"]
        var env = ProcessInfo.processInfo.environment
        let inheritedPath = env["PATH"]
        if Self.isMinimalSystemPath(inheritedPath) {
            env["THINKTANK_GUI_LAUNCH"] = "1"
        }
        env["PATH"] = Self.enrichedPath(existing: inheritedPath)
        env["THINKTANK_AUTH_TOKEN"] = token
        proc.environment = env

        let pipe = Pipe()
        proc.standardOutput = pipe
        proc.standardError = pipe
        self.outputPipe = pipe
        self.process = proc

        pipe.fileHandleForReading.readabilityHandler = { [weak self] handle in
            let data = handle.availableData
            guard !data.isEmpty, let chunk = String(data: data, encoding: .utf8) else { return }
            for line in chunk.split(separator: "\n") {
                if let parsedPort = Self.parseReadyPort(from: String(line)) {
                    Task { @MainActor [weak self] in
                        await self?.handleReady(port: parsedPort)
                    }
                }
            }
        }

        proc.terminationHandler = { [weak self] terminated in
            Task { @MainActor [weak self] in
                guard let self, self.process === terminated else { return }
                switch self.state {
                case .running:
                    self.state = .failed("后端进程意外退出 (code: \(terminated.terminationStatus))")
                case .starting:
                    // Crash during startup must not leave the UI stuck in `.starting`.
                    self.state = .failed("后端进程启动失败并退出 (code: \(terminated.terminationStatus))")
                case .stopped, .failed:
                    break
                }
                self.process = nil
                self.outputPipe = nil
                self.port = nil
            }
        }

        do {
            try proc.run()
        } catch {
            state = .failed("启动 Go 后端失败: \(error.localizedDescription)")
        }
    }

    /// Synchronously stops the bundled Go server so application termination cannot orphan it.
    /// Sends SIGTERM first and escalates to SIGKILL if the process does not exit promptly.
    func stop() {
        outputPipe?.fileHandleForReading.readabilityHandler = nil
        if let proc = process {
            proc.terminationHandler = nil
            if proc.isRunning {
                proc.terminate()
                let deadline = Date().addingTimeInterval(2.0)
                while proc.isRunning && Date() < deadline {
                    usleep(50_000)
                }
                if proc.isRunning {
                    kill(proc.processIdentifier, SIGKILL)
                    proc.waitUntilExit()
                } else {
                    proc.waitUntilExit()
                }
            }
        }
        process = nil
        outputPipe = nil
        port = nil
        authToken = ""
        state = .stopped
    }

    private func handleReady(port: Int) async {
        guard self.port == nil, case .starting = self.state else { return }
        self.port = port
        let client = APIClient(port: port, authToken: authToken)
        do {
            let health = try await client.fetchHealth()
            self.state = .running(port: port, health: "\(health.service) \(health.version) (DB: \(health.database))")
        } catch {
            self.state = .failed("健康检查失败: \(error.localizedDescription)")
        }
    }

    nonisolated private static func generateAuthToken() -> String {
        var bytes = [UInt8](repeating: 0, count: 32)
        let status = SecRandomCopyBytes(kSecRandomDefault, bytes.count, &bytes)
        if status == errSecSuccess {
            return bytes.map { String(format: "%02x", $0) }.joined()
        }
        return UUID().uuidString.replacingOccurrences(of: "-", with: "") + UUID().uuidString.replacingOccurrences(of: "-", with: "")
    }

    private func resolveServerBinary() -> URL? {
        // 1. Bundled inside ThinkTank.app/Contents/MacOS/thinktank-server
        let bundled = Bundle.main.bundleURL
            .appendingPathComponent("Contents/MacOS/thinktank-server")
        if FileManager.default.isExecutableFile(atPath: bundled.path) {
            return bundled
        }

        // 2. Sibling binary when running via SwiftPM
        let sibling = Bundle.main.executableURL?
            .deletingLastPathComponent()
            .appendingPathComponent("thinktank-server")
        if let sibling, FileManager.default.isExecutableFile(atPath: sibling.path) {
            return sibling
        }

        // 3. Development fallback via env var
        if let envPath = ProcessInfo.processInfo.environment["THINKTANK_SERVER_BIN"],
           FileManager.default.isExecutableFile(atPath: envPath) {
            return URL(fileURLWithPath: envPath)
        }

        return nil
    }

    nonisolated private static func parseReadyPort(from line: String) -> Int? {
        guard line.contains("THINKTANK_READY") else { return nil }
        for token in line.split(separator: " ") {
            if token.hasPrefix("port="), let p = Int(token.dropFirst("port=".count)) {
                return p
            }
        }
        return nil
    }

    nonisolated private static let minimalSystemPathDirs: Set<String> = [
        "/usr/bin",
        "/bin",
        "/usr/sbin",
        "/sbin",
        "/System/Cryptexes/App/usr/bin"
    ]

    nonisolated private static func isMinimalSystemPath(_ path: String?) -> Bool {
        guard let raw = path?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty else {
            return true
        }
        let entries = raw
            .split(separator: ":")
            .map { String($0).trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty }
        guard !entries.isEmpty else { return true }
        return entries.allSatisfy {
            minimalSystemPathDirs.contains(URL(fileURLWithPath: $0).standardizedFileURL.path)
        }
    }

    nonisolated private static func enrichedPath(existing: String?) -> String {
        let fm = FileManager.default
        let home = fm.homeDirectoryForCurrentUser.path

        var fallbackCandidates: [String] = [
            "/opt/homebrew/bin",
            "/opt/homebrew/sbin",
            "/usr/local/bin",
            "/usr/local/sbin",
            "/usr/local/go/bin",
            "\(home)/go/bin",
            "\(home)/.docker/bin",
            "/Applications/Docker.app/Contents/Resources/bin",
            "\(home)/.orbstack/bin",
            "\(home)/.rd/bin",
            "\(home)/.local/bin",
            "\(home)/.cargo/bin"
        ]

        if let pathDEntries = try? fm.contentsOfDirectory(atPath: "/etc/paths.d").sorted() {
            for file in pathDEntries {
                let full = "/etc/paths.d/\(file)"
                if let content = try? String(contentsOfFile: full, encoding: .utf8) {
                    for line in content.split(whereSeparator: \.isNewline) {
                        let trimmed = line.trimmingCharacters(in: .whitespaces)
                        if !trimmed.isEmpty, !trimmed.hasPrefix("#") {
                            fallbackCandidates.append(trimmed)
                        }
                    }
                }
            }
        }

        let existingDirs = (existing ?? "")
            .split(separator: ":")
            .map { String($0).trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty }

        let validFallbacks = fallbackCandidates.filter { dir in
            let normalized = URL(fileURLWithPath: dir).standardizedFileURL.path
            guard !minimalSystemPathDirs.contains(normalized) else { return false }
            var isDir: ObjCBool = false
            return fm.fileExists(atPath: normalized, isDirectory: &isDir) && isDir.boolValue
        }

        var ordered: [String] = []
        var seen: Set<String> = []
        func appendUnique(_ dir: String) {
            let normalized = URL(fileURLWithPath: dir).standardizedFileURL.path
            guard !normalized.isEmpty, !seen.contains(normalized) else { return }
            seen.insert(normalized)
            ordered.append(normalized)
        }

        if isMinimalSystemPath(existing) {
            validFallbacks.forEach(appendUnique)
            existingDirs.forEach(appendUnique)
        } else {
            existingDirs.forEach(appendUnique)
            validFallbacks.forEach(appendUnique)
        }

        for sysDir in ["/usr/bin", "/bin", "/usr/sbin", "/sbin"] {
            appendUnique(sysDir)
        }
        return ordered.joined(separator: ":")
    }
}
