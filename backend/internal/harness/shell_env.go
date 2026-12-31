package harness

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	shellEnvMarkerStart  = "__THINKTANK_SHELL_ENV_START__"
	shellEnvMarkerEnd    = "__THINKTANK_SHELL_ENV_END__"
	shellEnvProbeTimeout = 4 * time.Second
	shellEnvMaxCapture   = 256 * 1024
)

var (
	shellEnvMu      sync.Mutex
	shellEnvLoaded  bool
	shellEnvCached  map[string]string
	shellEnvProbeFn = probeUserShellEnv
)

// WarmShellEnvAsync triggers the one-time user shell environment probe in the background so
// macOS GUI launches resolve ~/.zprofile & ~/.zshrc PATH/JAVA_HOME/DOCKER_HOST before the first
// run_shell call without blocking server startup.
func WarmShellEnvAsync() {
	go func() {
		_ = getCachedUserShellEnv()
	}()
}

func getCachedUserShellEnv() map[string]string {
	if strings.TrimSpace(os.Getenv("THINKTANK_DISABLE_SHELL_ENV_PROBE")) == "1" {
		return nil
	}
	shellEnvMu.Lock()
	if shellEnvLoaded {
		cached := shellEnvCached
		shellEnvMu.Unlock()
		return cached
	}
	probeFn := shellEnvProbeFn
	shellEnvMu.Unlock()

	var probed map[string]string
	if probeFn != nil {
		probed = probeFn()
	}

	shellEnvMu.Lock()
	if !shellEnvLoaded {
		shellEnvCached = probed
		shellEnvLoaded = true
	}
	cached := shellEnvCached
	shellEnvMu.Unlock()
	return cached
}

func resetShellEnvCacheForTest(probeFn func() map[string]string) {
	shellEnvMu.Lock()
	defer shellEnvMu.Unlock()
	shellEnvLoaded = false
	shellEnvCached = nil
	if probeFn != nil {
		shellEnvProbeFn = probeFn
	} else {
		shellEnvProbeFn = probeUserShellEnv
	}
}

func probeUserShellEnv() map[string]string {
	if runtime.GOOS == "windows" {
		return nil
	}
	shellPath := resolveUserLoginShell()
	if shellPath == "" {
		return nil
	}

	awkBin := "/usr/bin/awk"
	if _, err := os.Stat(awkBin); err != nil {
		awkBin = "awk"
	}
	probeCmd := fmt.Sprintf(
		`%s 'BEGIN{printf "%s%%c",0; for(k in ENVIRON) printf "%%s=%%s%%c",k,ENVIRON[k],0; printf "%s%%c",0}'`,
		awkBin, shellEnvMarkerStart, shellEnvMarkerEnd,
	)

	baseName := strings.ToLower(filepath.Base(shellPath))
	flagAttempts := [][]string{{"-lc", probeCmd}}
	if baseName == "zsh" || baseName == "bash" || baseName == "fish" {
		flagAttempts = [][]string{
			{"-ilc", probeCmd},
			{"-lc", probeCmd},
		}
	}

	for _, args := range flagAttempts {
		if parsed := runShellEnvProbe(shellPath, args, shellEnvProbeTimeout); len(parsed) > 0 {
			return parsed
		}
	}
	return nil
}

func resolveUserLoginShell() string {
	candidates := []string{
		strings.TrimSpace(os.Getenv("SHELL")),
		"/bin/zsh",
		"/bin/bash",
		"/bin/sh",
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if info, err := os.Stat(c); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return c
		}
	}
	return ""
}

func runShellEnvProbe(shellPath string, args []string, timeout time.Duration) map[string]string {
	cmd := exec.Command(shellPath, args...)

	home, _ := os.UserHomeDir()
	if home != "" {
		cmd.Dir = home
	}

	username := strings.TrimSpace(os.Getenv("USER"))
	if username == "" {
		if u, err := user.Current(); err == nil {
			username = u.Username
		}
	}

	baseEnv := []string{
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"TERM=xterm-256color",
		"SHELL=" + shellPath,
		// Prevent oh-my-zsh auto-update or compinit prompts from stalling non-TTY probes.
		"DISABLE_AUTO_UPDATE=true",
		"ZSH_DISABLE_COMPFIX=true",
	}
	if home != "" {
		baseEnv = append(baseEnv, "HOME="+home)
	}
	if username != "" {
		baseEnv = append(baseEnv, "USER="+username, "LOGNAME="+username)
	}
	if tmpDir := strings.TrimSpace(os.Getenv("TMPDIR")); tmpDir != "" {
		baseEnv = append(baseEnv, "TMPDIR="+tmpDir)
	}
	cmd.Env = baseEnv
	// Setsid detaches from any controlling TTY while still starting a dedicated process group
	// (PGID == PID), preventing interactive shells (-i) from blocking on SIGTTIN/SIGTTOU job control.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.WaitDelay = time.Second

	var stdout cappedBuffer
	stdout.headLimit = shellEnvMaxCapture
	stdout.tailLimit = 0
	cmd.Stdout = &stdout
	// Discard stderr so noisy shell rc warnings do not interfere with marker extraction.
	cmd.Stderr = nil

	if err := cmd.Start(); err != nil {
		return nil
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-done:
	case <-timer.C:
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		<-done
		return nil
	}

	stdout.mu.Lock()
	raw := append([]byte(nil), stdout.head...)
	stdout.mu.Unlock()
	return parseProbedShellEnv(raw)
}

func parseProbedShellEnv(raw []byte) map[string]string {
	startToken := []byte(shellEnvMarkerStart + "\x00")
	startIdx := bytes.Index(raw, startToken)
	if startIdx < 0 {
		return nil
	}
	rest := raw[startIdx+len(startToken):]
	endIdx := bytes.Index(rest, []byte(shellEnvMarkerEnd))
	if endIdx < 0 {
		return nil
	}
	payload := rest[:endIdx]

	out := make(map[string]string)
	for _, entry := range bytes.Split(payload, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		eq := bytes.IndexByte(entry, '=')
		if eq <= 0 {
			continue
		}
		key := string(entry[:eq])
		val := string(entry[eq+1:])
		if isSensitiveEnvName(key) || isIgnoredProbedEnvName(key) {
			continue
		}
		out[key] = val
	}
	return out
}

func isIgnoredProbedEnvName(name string) bool {
	switch name {
	case "PWD", "OLDPWD", "SHLVL", "_",
		"TERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "TERM_SESSION_ID", "SHELL_SESSION_ID",
		"PS1", "PS2", "PS3", "PS4", "PROMPT", "RPROMPT",
		"DISABLE_AUTO_UPDATE", "ZSH_DISABLE_COMPFIX",
		"TMPDIR", "HOME", "USER", "LOGNAME", "SHELL",
		"COMMAND_MODE", "XPC_FLAGS", "XPC_SERVICE_NAME", "SECURITYSESSIONID",
		"__CF_USER_TEXT_ENCODING", "__CFBundleIdentifier", "LaunchInstanceID":
		return true
	default:
		return false
	}
}

func isMinimalSystemPathDir(dir string) bool {
	clean := filepath.Clean(strings.TrimSpace(dir))
	switch clean {
	case "/usr/bin", "/bin", "/usr/sbin", "/sbin", "/System/Cryptexes/App/usr/bin":
		return true
	default:
		return false
	}
}

func isMinimalSystemPath(pathStr string) bool {
	trimmed := strings.TrimSpace(pathStr)
	if trimmed == "" {
		return true
	}
	hasEntry := false
	for _, part := range filepath.SplitList(trimmed) {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		hasEntry = true
		if !isMinimalSystemPathDir(p) {
			return false
		}
	}
	return hasEntry || trimmed == ""
}

func defaultToolFallbackDirs(home string) []string {
	candidates := []string{
		"/opt/homebrew/bin",
		"/opt/homebrew/sbin",
		"/usr/local/bin",
		"/usr/local/sbin",
		"/usr/local/go/bin",
	}
	if home != "" {
		candidates = append(candidates,
			filepath.Join(home, "go", "bin"),
			filepath.Join(home, ".docker", "bin"),
		)
	}
	if runtime.GOOS == "darwin" {
		candidates = append(candidates, "/Applications/Docker.app/Contents/Resources/bin")
	}
	if home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".orbstack", "bin"),
			filepath.Join(home, ".rd", "bin"),
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".cargo", "bin"),
		)
	}
	if runtime.GOOS == "darwin" {
		candidates = append(candidates, readEtcPathsD("/etc/paths.d")...)
	}

	out := make([]string, 0, len(candidates))
	seen := make(map[string]bool, len(candidates))
	for _, c := range candidates {
		clean := filepath.Clean(strings.TrimSpace(c))
		if clean == "" || clean == "." || seen[clean] || isMinimalSystemPathDir(clean) {
			continue
		}
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			seen[clean] = true
			out = append(out, clean)
		}
	}
	return out
}

func readEtcPathsD(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	var dirs []string
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			dirs = append(dirs, trimmed)
		}
	}
	return dirs
}

func mergeShellPath(parentPath, probedPath string, fallbackDirs []string, preferProbed bool) string {
	var ordered []string
	seen := make(map[string]bool)
	addDir := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		clean := filepath.Clean(trimmed)
		if seen[clean] {
			return
		}
		seen[clean] = true
		ordered = append(ordered, clean)
	}
	addList := func(pathList string) {
		for _, p := range filepath.SplitList(pathList) {
			addDir(p)
		}
	}

	if preferProbed {
		if strings.TrimSpace(probedPath) != "" {
			addList(probedPath)
			for _, d := range fallbackDirs {
				addDir(d)
			}
			addList(parentPath)
		} else {
			// Probe failed or disabled under GUI launch: keep any non-system parent dirs and
			// fallback tool dirs ahead of bare system dirs (/usr/bin) so Homebrew/Docker win.
			var systemDirs []string
			for _, p := range filepath.SplitList(parentPath) {
				if isMinimalSystemPathDir(p) {
					systemDirs = append(systemDirs, p)
				} else {
					addDir(p)
				}
			}
			for _, d := range fallbackDirs {
				addDir(d)
			}
			for _, d := range systemDirs {
				addDir(d)
			}
		}
	} else {
		addList(parentPath)
		addList(probedPath)
		for _, d := range fallbackDirs {
			addDir(d)
		}
	}

	if runtime.GOOS != "windows" {
		for _, sysDir := range []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
			addDir(sysDir)
		}
	}
	return strings.Join(ordered, string(os.PathListSeparator))
}

func resolveFallbackJavaHome(mergedPath string) string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	// If a non-stub java binary is already present in PATH, do not override it.
	for _, dir := range filepath.SplitList(mergedPath) {
		clean := filepath.Clean(strings.TrimSpace(dir))
		if clean == "" || isMinimalSystemPathDir(clean) {
			continue
		}
		javaBin := filepath.Join(clean, "java")
		if info, err := os.Stat(javaBin); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return ""
		}
	}
	// If system JVMs exist, /usr/bin/java and /usr/libexec/java_home already work natively.
	if entries, err := os.ReadDir("/Library/Java/JavaVirtualMachines"); err == nil && len(entries) > 0 {
		return ""
	}

	candidates := []string{
		"/opt/homebrew/opt/openjdk/libexec/openjdk.jdk/Contents/Home",
		"/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home",
		"/opt/homebrew/opt/openjdk@17/libexec/openjdk.jdk/Contents/Home",
		"/opt/homebrew/opt/openjdk@11/libexec/openjdk.jdk/Contents/Home",
		"/usr/local/opt/openjdk/libexec/openjdk.jdk/Contents/Home",
		"/usr/local/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home",
		"/usr/local/opt/openjdk@17/libexec/openjdk.jdk/Contents/Home",
		"/usr/local/opt/openjdk@11/libexec/openjdk.jdk/Contents/Home",
	}
	for _, pattern := range []string{
		"/opt/homebrew/opt/openjdk@*/libexec/openjdk.jdk/Contents/Home",
		"/usr/local/opt/openjdk@*/libexec/openjdk.jdk/Contents/Home",
	} {
		if matches, err := filepath.Glob(pattern); err == nil {
			sort.Strings(matches)
			candidates = append(candidates, matches...)
		}
	}

	for _, home := range candidates {
		javaBin := filepath.Join(home, "bin", "java")
		if info, err := os.Stat(javaBin); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return home
		}
	}
	return ""
}

func buildSanitizedShellEnv(
	parentEnv []string,
	probedEnv map[string]string,
	fallbackDirs []string,
	guiLaunch bool,
	extra map[string]string,
) []string {
	vals := make(map[string]string, len(parentEnv)+len(probedEnv)+len(extra)+2)
	order := make([]string, 0, len(parentEnv)+len(probedEnv)+len(extra)+2)
	set := func(k, v string) {
		if _, exists := vals[k]; !exists {
			order = append(order, k)
		}
		vals[k] = v
	}

	parentPath := ""
	for _, kv := range parentEnv {
		idx := strings.IndexByte(kv, '=')
		if idx <= 0 {
			continue
		}
		k := kv[:idx]
		v := kv[idx+1:]
		if k == "PATH" {
			parentPath = v
		}
		if isSensitiveEnvName(k) {
			continue
		}
		set(k, v)
	}

	probedPath := ""
	if len(probedEnv) > 0 {
		probedKeys := make([]string, 0, len(probedEnv))
		for k := range probedEnv {
			probedKeys = append(probedKeys, k)
		}
		sort.Strings(probedKeys)
		for _, k := range probedKeys {
			v := probedEnv[k]
			if k == "PATH" {
				probedPath = v
				continue
			}
			if isSensitiveEnvName(k) || isIgnoredProbedEnvName(k) {
				continue
			}
			if existing, exists := vals[k]; !exists || strings.TrimSpace(existing) == "" {
				set(k, v)
			}
		}
	}

	preferProbed := guiLaunch || isMinimalSystemPath(parentPath)
	mergedPath := mergeShellPath(parentPath, probedPath, fallbackDirs, preferProbed)
	set("PATH", mergedPath)

	if strings.TrimSpace(vals["JAVA_HOME"]) == "" {
		if jh := resolveFallbackJavaHome(mergedPath); jh != "" {
			set("JAVA_HOME", jh)
		}
	}

	set("TERM", "xterm-256color")

	if len(extra) > 0 {
		extraKeys := make([]string, 0, len(extra))
		for k := range extra {
			if strings.TrimSpace(k) != "" {
				extraKeys = append(extraKeys, k)
			}
		}
		sort.Strings(extraKeys)
		for _, k := range extraKeys {
			set(k, extra[k])
		}
	}

	env := make([]string, 0, len(order))
	for _, k := range order {
		env = append(env, k+"="+vals[k])
	}
	return env
}
