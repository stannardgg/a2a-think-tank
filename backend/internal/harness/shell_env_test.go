package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseProbedShellEnvHandlesNoiseMultilineAndFiltersSecrets(t *testing.T) {
	raw := "Welcome to zsh!\nLast login: Tue Dec 30\n" +
		shellEnvMarkerStart + "\x00" +
		"PATH=/opt/homebrew/bin:/Users/test/.docker/bin:/usr/bin:/bin\x00" +
		"JAVA_HOME=/opt/homebrew/opt/openjdk@17/libexec/openjdk.jdk/Contents/Home\x00" +
		"DOCKER_HOST=unix:///Users/test/.docker/run/docker.sock\x00" +
		"MULTILINE_OPT=foo=bar\nsecond=line\x00" +
		"DASHSCOPE_API_KEY=sk-secret-value\x00" +
		"GITHUB_TOKEN=ghp_secret\x00" +
		"THINKTANK_AUTH_TOKEN=internal\x00" +
		"PWD=/should/be/ignored\x00" +
		"SHLVL=3\x00" +
		"DISABLE_AUTO_UPDATE=true\x00" +
		shellEnvMarkerEnd + "\x00" +
		"trailing noise\n"

	parsed := parseProbedShellEnv([]byte(raw))
	if parsed == nil {
		t.Fatalf("expected non-nil parsed env")
	}
	if got := parsed["PATH"]; got != "/opt/homebrew/bin:/Users/test/.docker/bin:/usr/bin:/bin" {
		t.Fatalf("unexpected PATH: %q", got)
	}
	if got := parsed["JAVA_HOME"]; !strings.Contains(got, "openjdk@17") {
		t.Fatalf("unexpected JAVA_HOME: %q", got)
	}
	if got := parsed["DOCKER_HOST"]; got != "unix:///Users/test/.docker/run/docker.sock" {
		t.Fatalf("unexpected DOCKER_HOST: %q", got)
	}
	if got := parsed["MULTILINE_OPT"]; got != "foo=bar\nsecond=line" {
		t.Fatalf("unexpected MULTILINE_OPT: %q", got)
	}
	for _, stripped := range []string{"DASHSCOPE_API_KEY", "GITHUB_TOKEN", "THINKTANK_AUTH_TOKEN", "PWD", "SHLVL", "DISABLE_AUTO_UPDATE"} {
		if _, ok := parsed[stripped]; ok {
			t.Fatalf("expected %s to be stripped from probed env", stripped)
		}
	}
}

func TestBuildSanitizedShellEnvGUILaunchPrefersProbedAndFallbacks(t *testing.T) {
	parentEnv := []string{
		"HOME=/Users/demo",
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"THINKTANK_AUTH_TOKEN=secret-token",
		"THINKTANK_GUI_LAUNCH=1",
		"OPENAI_API_KEY=sk-nope",
		"EXISTING_CUSTOM=from-parent",
	}
	probedEnv := map[string]string{
		"PATH":            "/opt/homebrew/opt/openjdk@17/bin:/opt/homebrew/bin:/Users/demo/.docker/bin:/usr/bin:/bin",
		"JAVA_HOME":       "/opt/homebrew/opt/openjdk@17/libexec/openjdk.jdk/Contents/Home",
		"DOCKER_HOST":     "unix:///Users/demo/.docker/run/docker.sock",
		"LANG":            "C.UTF-8",
		"EXISTING_CUSTOM": "from-probe-should-not-override-parent",
		"DASHSCOPE_API_KEY": "sk-must-not-leak",
	}
	fallbacks := []string{
		"/opt/homebrew/bin",
		"/Applications/Docker.app/Contents/Resources/bin",
	}
	extra := map[string]string{
		"QA_SANDBOX_DIR": "/tmp/sandbox_1",
		"TERM":           "vt100",
	}

	env := buildSanitizedShellEnv(parentEnv, probedEnv, fallbacks, true, extra)
	asMap := make(map[string]string, len(env))
	counts := make(map[string]int, len(env))
	for _, kv := range env {
		idx := strings.IndexByte(kv, '=')
		if idx <= 0 {
			t.Fatalf("malformed env entry: %q", kv)
		}
		k, v := kv[:idx], kv[idx+1:]
		asMap[k] = v
		counts[k]++
	}

	for k, c := range counts {
		if c != 1 {
			t.Fatalf("expected unique env key %s, saw %d entries", k, c)
		}
	}
	for _, forbidden := range []string{"THINKTANK_AUTH_TOKEN", "THINKTANK_GUI_LAUNCH", "OPENAI_API_KEY", "DASHSCOPE_API_KEY"} {
		if _, ok := asMap[forbidden]; ok {
			t.Fatalf("expected sensitive var %s to be stripped", forbidden)
		}
	}
	if asMap["JAVA_HOME"] != probedEnv["JAVA_HOME"] {
		t.Fatalf("expected JAVA_HOME from probed env, got %q", asMap["JAVA_HOME"])
	}
	if asMap["DOCKER_HOST"] != probedEnv["DOCKER_HOST"] {
		t.Fatalf("expected DOCKER_HOST from probed env, got %q", asMap["DOCKER_HOST"])
	}
	if asMap["EXISTING_CUSTOM"] != "from-parent" {
		t.Fatalf("expected parent env var to take precedence over probe, got %q", asMap["EXISTING_CUSTOM"])
	}
	if asMap["QA_SANDBOX_DIR"] != "/tmp/sandbox_1" || asMap["TERM"] != "vt100" {
		t.Fatalf("expected extra overrides to win, got QA_SANDBOX_DIR=%q TERM=%q", asMap["QA_SANDBOX_DIR"], asMap["TERM"])
	}

	pathParts := filepath.SplitList(asMap["PATH"])
	idxOf := func(target string) int {
		for i, p := range pathParts {
			if p == target {
				return i
			}
		}
		return -1
	}
	if idxOf("/opt/homebrew/opt/openjdk@17/bin") < 0 || idxOf("/opt/homebrew/opt/openjdk@17/bin") > idxOf("/usr/bin") {
		t.Fatalf("expected probed openjdk bin ahead of /usr/bin, got PATH=%s", asMap["PATH"])
	}
	if idxOf("/Users/demo/.docker/bin") < 0 || idxOf("/Applications/Docker.app/Contents/Resources/bin") < 0 {
		t.Fatalf("expected docker paths in merged PATH, got PATH=%s", asMap["PATH"])
	}
}

func TestBuildSanitizedShellEnvGUILaunchFallbackWhenProbeFails(t *testing.T) {
	parentEnv := []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	fallbacks := []string{"/opt/homebrew/bin", "/Applications/Docker.app/Contents/Resources/bin"}

	env := buildSanitizedShellEnv(parentEnv, nil, fallbacks, true, nil)
	var gotPath string
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			gotPath = strings.TrimPrefix(kv, "PATH=")
		}
	}
	parts := filepath.SplitList(gotPath)
	if len(parts) < 3 || parts[0] != "/opt/homebrew/bin" || parts[1] != "/Applications/Docker.app/Contents/Resources/bin" {
		t.Fatalf("expected fallback tool dirs ahead of /usr/bin when probe fails, got PATH=%s", gotPath)
	}
}

func TestBuildSanitizedShellEnvCLILaunchPreservesCallerPrecedence(t *testing.T) {
	parentEnv := []string{"PATH=/my/active/venv/bin:/usr/bin:/bin"}
	probedEnv := map[string]string{"PATH": "/opt/homebrew/bin:/usr/bin:/bin"}
	fallbacks := []string{"/Applications/Docker.app/Contents/Resources/bin"}

	env := buildSanitizedShellEnv(parentEnv, probedEnv, fallbacks, false, nil)
	var gotPath string
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			gotPath = strings.TrimPrefix(kv, "PATH=")
		}
	}
	parts := filepath.SplitList(gotPath)
	if len(parts) == 0 || parts[0] != "/my/active/venv/bin" {
		t.Fatalf("expected caller virtualenv PATH to remain first for non-GUI launch, got PATH=%s", gotPath)
	}
	if !strings.Contains(gotPath, "/opt/homebrew/bin") || !strings.Contains(gotPath, "/Applications/Docker.app/Contents/Resources/bin") {
		t.Fatalf("expected missing probed and fallback dirs to be appended, got PATH=%s", gotPath)
	}
}

func TestRunShellEnrichesMinimalMacOSGUIEnvironment(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	t.Setenv("THINKTANK_GUI_LAUNCH", "1")
	t.Setenv("THINKTANK_AUTH_TOKEN", "must-not-leak")
	t.Setenv("JAVA_HOME", "")

	// Force fallback-only deterministic path in case the test host restricts dotfile reads.
	resetShellEnvCacheForTest(func() map[string]string {
		return map[string]string{
			"PATH": "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin",
			"LANG": "C.UTF-8",
		}
	})
	t.Cleanup(func() { resetShellEnvCacheForTest(nil) })

	args, _ := json.Marshal(map[string]string{
		"command": `echo "PATH=$PATH"; echo "AUTH=$THINKTANK_AUTH_TOKEN"; echo "GUI=$THINKTANK_GUI_LAUNCH"; echo "JAVA_HOME=$JAVA_HOME"`,
	})
	res, err := execRunShell(context.Background(), string(args), ExecContext{
		WorkingDir:      t.TempDir(),
		CommandTimeoutS: 10,
	})
	if err != nil || res.IsError {
		t.Fatalf("execRunShell failed: err=%v res=%+v", err, res)
	}
	if !strings.Contains(res.Output, "AUTH=\n") || !strings.Contains(res.Output, "GUI=\n") {
		t.Fatalf("expected THINKTANK_* env vars to be stripped, got:\n%s", res.Output)
	}
	if !strings.Contains(res.Output, "/opt/homebrew/bin") {
		t.Fatalf("expected enriched PATH to contain /opt/homebrew/bin, got:\n%s", res.Output)
	}
	if runtime.GOOS == "darwin" {
		if _, statErr := os.Stat("/Applications/Docker.app/Contents/Resources/bin/docker"); statErr == nil {
			dockerArgs, _ := json.Marshal(map[string]string{"command": "command -v docker && docker --version"})
			dRes, dErr := execRunShell(context.Background(), string(dockerArgs), ExecContext{
				WorkingDir:      t.TempDir(),
				CommandTimeoutS: 10,
			})
			if dErr != nil || dRes.IsError || !strings.Contains(dRes.Output, "Docker version") {
				t.Fatalf("expected run_shell to resolve local docker binary, err=%v res=%+v", dErr, dRes)
			}
		}
		if _, statErr := os.Stat("/opt/homebrew/opt/openjdk/libexec/openjdk.jdk/Contents/Home/bin/java"); statErr == nil {
			javaArgs, _ := json.Marshal(map[string]string{"command": "java -version"})
			jRes, jErr := execRunShell(context.Background(), string(javaArgs), ExecContext{
				WorkingDir:      t.TempDir(),
				CommandTimeoutS: 10,
			})
			if jErr != nil || jRes.IsError || !strings.Contains(strings.ToLower(jRes.Output), "openjdk") {
				t.Fatalf("expected run_shell to run local java via JAVA_HOME fallback, err=%v res=%+v", jErr, jRes)
			}
		}
	}
}

func TestProbeUserShellEnvExtractsRealPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix-only test")
	}
	env := probeUserShellEnv()
	if len(env) == 0 {
		t.Fatalf("expected probeUserShellEnv to return non-empty env map")
	}
	if strings.TrimSpace(env["PATH"]) == "" {
		t.Fatalf("expected probeUserShellEnv to include PATH, got %+v", env)
	}
}
