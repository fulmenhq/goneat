package doctor

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestStaleManagedShadowHint(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("GONEAT_HOME", tmpHome)

	binName := "syft"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	stalePath := filepath.Join(tmpHome, "tools", "bin", "syft@1.33.0", binName)
	if err := os.MkdirAll(filepath.Dir(stalePath), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stalePath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	hint := staleManagedShadowHint(Tool{Name: "syft"}, "/opt/homebrew/bin/syft", "1.57.2")
	if !strings.Contains(hint, "syft@1.33.0") {
		t.Fatalf("expected stale shadow hint mentioning syft@1.33.0, got %q", hint)
	}

	// No hint when PATH is older or equal to managed.
	if none := staleManagedShadowHint(Tool{Name: "syft"}, "/opt/homebrew/bin/syft", "1.33.0"); none != "" {
		t.Fatalf("expected empty hint when versions match, got %q", none)
	}
}
