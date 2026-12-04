package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/3leaps/sysprims/timeout"
)

// hookChildEnv is set in the environment of every goneat process a hook
// command starts. Hook mode refuses to run when it is set, so a manifest
// command cannot start hook mode again.
const hookChildEnv = "GONEAT_HOOK_CHILD"

const (
	// hookChildDefaultTimeout applies when the caller's context has no deadline.
	hookChildDefaultTimeout = 2 * time.Minute
	// hookChildKillAfter is the grace period between SIGTERM and SIGKILL.
	hookChildKillAfter = 5 * time.Second
	// hookChildMaxOutput bounds the captured stdout and stderr of a child.
	hookChildMaxOutput = 4 << 20
)

// hookSelfExecutable returns the goneat binary hook commands run. Tests
// replace it.
var hookSelfExecutable = os.Executable

// hookChildOutput receives a child's captured stdout and stderr. Tests
// replace them.
var (
	hookChildStdout io.Writer = os.Stdout
	hookChildStderr io.Writer = os.Stderr
)

// insideHookChild reports whether this process was started by a hook command.
func insideHookChild() bool {
	return os.Getenv(hookChildEnv) != ""
}

// runGoneatChild runs `goneat <args>` as a child process in its own process
// group (Unix) or Job Object (Windows). When ctx is done or its deadline
// passes, the whole process tree is terminated, including tools the child
// started. The child's output is captured and written when it exits.
func runGoneatChild(ctx context.Context, args []string) error {
	self, err := hookSelfExecutable()
	if err != nil {
		return fmt.Errorf("cannot locate the goneat executable: %w", err)
	}
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}

	limit := hookChildDefaultTimeout
	if deadline, ok := ctx.Deadline(); ok {
		limit = time.Until(deadline)
		if limit <= 0 {
			return fmt.Errorf("goneat %s not started: %w", args[0], context.DeadlineExceeded)
		}
	}

	cfg := timeout.DefaultTimeoutConfig()
	cfg.KillAfter = hookChildKillAfter
	cfg.PreserveStatus = true
	cfg.Cwd = wd
	cfg.Env = map[string]string{hookChildEnv: "1"}
	cfg.MaxStdoutBytes = hookChildMaxOutput
	cfg.MaxStderrBytes = hookChildMaxOutput

	result, err := timeout.RunWithTimeoutContext(ctx, self, args, limit, cfg)
	if result != nil {
		_, _ = hookChildStdout.Write(result.Stdout)
		_, _ = hookChildStderr.Write(result.Stderr)
		if result.StdoutTruncated || result.StderrTruncated {
			_, _ = fmt.Fprintf(hookChildStderr, "goneat %s: output truncated at %d bytes\n", args[0], hookChildMaxOutput)
		}
	}
	if err != nil {
		return fmt.Errorf("goneat %s failed to run: %w", args[0], err)
	}
	if !result.Completed() {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("goneat %s stopped: %w", args[0], ctxErr)
		}
		return fmt.Errorf("goneat %s stopped (%s): %w", args[0], result.Status, context.DeadlineExceeded)
	}
	if result.ExitCode != nil && *result.ExitCode != 0 {
		return fmt.Errorf("goneat %s exited with status %d", args[0], *result.ExitCode)
	}
	return nil
}
