//go:build !windows

package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fulmenhq/goneat/internal/assess"
	"github.com/spf13/cobra"
)

// processGone reports whether pid has exited. A killed process whose new
// parent does not reap it stays a zombie; that counts as gone. CI containers
// run a non-reaping PID 1 (tail -f /dev/null), so orphaned grandchildren end
// up as zombies there.
func processGone(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return true
	}
	if stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		// Field 3, after the parenthesised command name, is the state.
		if i := bytes.LastIndexByte(stat, ')'); i >= 0 && i+2 < len(stat) {
			return stat[i+2] == 'Z'
		}
		return false
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return true
	}
	return strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
}

// fakeGoneat installs a shell script as the hook child executable and
// captures child output. It returns the script directory.
func fakeGoneat(t *testing.T, body string) (dir string, stdout, stderr *bytes.Buffer) {
	t.Helper()
	dir = t.TempDir()
	script := filepath.Join(dir, "goneat")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatalf("write fake goneat: %v", err)
	}
	stdout, stderr = &bytes.Buffer{}, &bytes.Buffer{}
	prevExe, prevOut, prevErr := hookSelfExecutable, hookChildStdout, hookChildStderr
	hookSelfExecutable = func() (string, error) { return script, nil }
	hookChildStdout, hookChildStderr = stdout, stderr
	t.Cleanup(func() {
		hookSelfExecutable, hookChildStdout, hookChildStderr = prevExe, prevOut, prevErr
	})
	return dir, stdout, stderr
}

func TestRunInternalFormat_RunsCheckOnceAsChild(t *testing.T) {
	dir, stdout, _ := fakeGoneat(t, `echo "$@" >> "$(dirname "$0")/calls"
echo "$GONEAT_HOOK_CHILD" > "$(dirname "$0")/env"
echo child-out
`)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := runInternalFormat(ctx, []string{"--check=false", "docs"}); err != nil {
		t.Fatalf("runInternalFormat: %v", err)
	}

	calls, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil {
		t.Fatalf("read calls: %v", err)
	}
	if got := strings.TrimSpace(string(calls)); got != "format docs --check" {
		t.Fatalf("child args = %q, want one call %q", got, "format docs --check")
	}
	env, _ := os.ReadFile(filepath.Join(dir, "env"))
	if strings.TrimSpace(string(env)) != "1" {
		t.Fatalf("child %s = %q, want 1", hookChildEnv, strings.TrimSpace(string(env)))
	}
	if !strings.Contains(stdout.String(), "child-out") {
		t.Fatalf("child stdout not forwarded: %q", stdout.String())
	}
}

func TestHookDependenciesCommand_DropsWritingFlags(t *testing.T) {
	dir, _, _ := fakeGoneat(t, `echo "$@" >> "$(dirname "$0")/calls"
`)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	handler := createInternalCommandHandler(&cobra.Command{}, "pre-commit", &HookConfig{}, assess.AssessmentConfig{}, assess.OutputFormat(""))
	if err := handler(ctx, "dependencies", []string{"--licenses", "--sbom", "--output", "x.json"}); err != nil {
		t.Fatalf("dependencies hook command: %v", err)
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
	if got := strings.TrimSpace(string(calls)); got != "dependencies --licenses" {
		t.Fatalf("child args = %q, want %q", got, "dependencies --licenses")
	}
}

func TestRunGoneatChild_NonZeroExitFails(t *testing.T) {
	_, _, stderr := fakeGoneat(t, `echo drift >&2
exit 3
`)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	err := runGoneatChild(ctx, []string{"format", "--check"})
	if err == nil || !strings.Contains(err.Error(), "status 3") {
		t.Fatalf("err = %v, want exit status 3", err)
	}
	if !strings.Contains(stderr.String(), "drift") {
		t.Fatalf("child stderr not forwarded: %q", stderr.String())
	}
}

func TestRunGoneatChild_TimeoutKillsProcessTree(t *testing.T) {
	dir, _, _ := fakeGoneat(t, `sleep 60 &
echo $! > "$(dirname "$0")/grandchild"
wait
`)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	start := time.Now()
	err := runGoneatChild(ctx, []string{"format", "--check"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Fatalf("child not stopped promptly: %s", elapsed)
	}

	raw, readErr := os.ReadFile(filepath.Join(dir, "grandchild"))
	if readErr != nil {
		t.Fatalf("read grandchild pid: %v", readErr)
	}
	pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw)))
	if convErr != nil || pid <= 0 {
		t.Fatalf("bad grandchild pid %q", raw)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !processGone(pid) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("grandchild %d survived the timeout", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRunHookMode_RefusesInsideHookChild(t *testing.T) {
	t.Setenv(hookChildEnv, "1")
	err := runHookMode(&cobra.Command{}, "pre-commit", "", assess.AssessmentConfig{}, assess.OutputFormat(""))
	if err == nil || !strings.Contains(err.Error(), hookChildEnv) {
		t.Fatalf("err = %v, want refusal naming %s", err, hookChildEnv)
	}
}

func TestRunGoneatChild_TimeoutSendsSIGTERMFirst(t *testing.T) {
	dir, _, _ := fakeGoneat(t, `trap 'echo term > "$(dirname "$0")/got-term"; exit 0' TERM
while :; do sleep 0.1; done
`)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	err := runGoneatChild(ctx, []string{"format", "--check"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "got-term")); statErr != nil {
		t.Fatalf("child did not receive SIGTERM before any SIGKILL: %v", statErr)
	}
}

func TestRunGoneatChild_EscalatesToSIGKILL(t *testing.T) {
	dir, _, _ := fakeGoneat(t, `trap '' TERM
sleep 60 &
echo $! > "$(dirname "$0")/grandchild"
while :; do sleep 0.1; done
`)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	start := time.Now()
	err := runGoneatChild(ctx, []string{"format", "--check"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > hookChildKillAfter+15*time.Second {
		t.Fatalf("SIGTERM-ignoring child not killed promptly: %s", elapsed)
	}

	raw, readErr := os.ReadFile(filepath.Join(dir, "grandchild"))
	if readErr != nil {
		t.Fatalf("read grandchild pid: %v", readErr)
	}
	pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw)))
	if convErr != nil || pid <= 0 {
		t.Fatalf("bad grandchild pid %q", raw)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !processGone(pid) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("SIGTERM-ignoring grandchild %d survived escalation", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRunHookMode_SIGHUPStopsChild(t *testing.T) {
	dir, _, _ := fakeGoneat(t, `echo $$ > "$(dirname "$0")/child"
while :; do sleep 0.1; done
`)
	manifest := filepath.Join(dir, "hooks.yaml")
	if err := os.WriteFile(manifest, []byte(`version: "1.0.0"
hooks:
  pre-commit:
    - command: "format"
      args: ["--check"]
      timeout: "60s"
`), 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	go func() {
		pidFile := filepath.Join(dir, "child")
		for i := 0; i < 100; i++ {
			if _, err := os.Stat(pidFile); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		// Without SIGHUP in the hook's signal set, this ends the test binary.
		_ = syscall.Kill(os.Getpid(), syscall.SIGHUP)
	}()

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	start := time.Now()
	err := runHookMode(cmd, "pre-commit", manifest, assess.AssessmentConfig{}, assess.OutputFormat(""))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > 30*time.Second {
		t.Fatalf("hook did not stop promptly after SIGHUP: %s", elapsed)
	}

	raw, readErr := os.ReadFile(filepath.Join(dir, "child"))
	if readErr != nil {
		t.Fatalf("read child pid: %v", readErr)
	}
	pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw)))
	if convErr != nil || pid <= 0 {
		t.Fatalf("bad child pid %q", raw)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !processGone(pid) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("child %d survived SIGHUP to the hook", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
