package tools

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeFakeExecutable(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestResolveBinary_HighestSemverAndMinimumVersion(t *testing.T) {
	binName := "syft"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}

	t.Run("managed dir with two versions picks highest semver", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("GONEAT_HOME", tmpHome)
		t.Setenv("GONEAT_TOOL_SYFT", "")

		oldPath := filepath.Join(tmpHome, "tools", "bin", "syft@1.33.0", binName)
		newPath := filepath.Join(tmpHome, "tools", "bin", "syft@1.57.2", binName)
		writeFakeExecutable(t, oldPath)
		writeFakeExecutable(t, newPath)

		got, err := ResolveBinary("syft", ResolveOptions{AllowPath: false})
		if err != nil {
			t.Fatalf("ResolveBinary error: %v", err)
		}
		if got != newPath {
			t.Fatalf("got %s, want %s", got, newPath)
		}
	})

	t.Run("below-minimum managed falls through to qualifying PATH", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("GONEAT_HOME", tmpHome)
		t.Setenv("GONEAT_TOOL_SYFT", "")

		staleManaged := filepath.Join(tmpHome, "tools", "bin", "syft@1.33.0", binName)
		writeFakeExecutable(t, staleManaged)

		pathDir := t.TempDir()
		pathBin := filepath.Join(pathDir, binName)
		writeFakeExecutable(t, pathBin)
		t.Setenv("PATH", pathDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		got, err := ResolveBinary("syft", ResolveOptions{
			AllowPath:      true,
			MinimumVersion: "1.57.2",
			VersionDetector: func(p string) (string, error) {
				return "1.57.2", nil
			},
		})
		if err != nil {
			t.Fatalf("ResolveBinary error: %v", err)
		}
		if got != pathBin {
			t.Fatalf("got %s, want PATH binary %s", got, pathBin)
		}
	})

	t.Run("below-minimum everywhere returns error naming minimum", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("GONEAT_HOME", tmpHome)
		t.Setenv("GONEAT_TOOL_SYFT", "")

		staleManaged := filepath.Join(tmpHome, "tools", "bin", "syft@1.33.0", binName)
		writeFakeExecutable(t, staleManaged)

		pathDir := t.TempDir()
		pathBin := filepath.Join(pathDir, binName)
		writeFakeExecutable(t, pathBin)
		t.Setenv("PATH", pathDir)

		_, err := ResolveBinary("syft", ResolveOptions{
			AllowPath:      true,
			MinimumVersion: "1.57.2",
			VersionDetector: func(p string) (string, error) {
				return "1.55.0", nil
			},
		})
		if err == nil {
			t.Fatal("expected error when all candidates are below minimum_version")
		}
		if !strings.Contains(err.Error(), "1.57.2") {
			t.Fatalf("expected error to name minimum 1.57.2, got: %v", err)
		}
	})
}
