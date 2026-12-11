package tools

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeFakeExecutable(t *testing.T, path string, version string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	script := "#!/bin/sh\necho \"Version: " + version + "\"\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestResolveBinary_HighestSemverAndMinimumVersion(t *testing.T) {
	binName := "syft"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}

	t.Run("managed dir with 1.9.0 and 1.10.0 picks highest semver (not lexical)", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("GONEAT_HOME", tmpHome)
		t.Setenv("GONEAT_TOOL_SYFT", "")

		v19 := filepath.Join(tmpHome, "tools", "bin", "syft@1.9.0", binName)
		v110 := filepath.Join(tmpHome, "tools", "bin", "syft@1.10.0", binName)
		latest := filepath.Join(tmpHome, "tools", "bin", "syft@latest", binName)
		writeFakeExecutable(t, v19, "1.9.0")
		writeFakeExecutable(t, v110, "1.10.0")
		writeFakeExecutable(t, latest, "0.1.0")

		got, err := ResolveBinary("syft", ResolveOptions{AllowPath: false})
		if err != nil {
			t.Fatalf("ResolveBinary error: %v", err)
		}
		if got != v110 {
			t.Fatalf("got %s, want %s", got, v110)
		}
	})

	t.Run("below-minimum managed falls through to qualifying PATH", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("GONEAT_HOME", tmpHome)
		t.Setenv("GONEAT_TOOL_SYFT", "")

		staleManaged := filepath.Join(tmpHome, "tools", "bin", "syft@1.33.0", binName)
		writeFakeExecutable(t, staleManaged, "1.33.0")

		pathDir := t.TempDir()
		pathBin := filepath.Join(pathDir, binName)
		writeFakeExecutable(t, pathBin, "1.57.2")
		t.Setenv("PATH", pathDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		got, err := ResolveBinary("syft", ResolveOptions{
			AllowPath:      true,
			MinimumVersion: "1.57.2",
			VersionDetector: func(p string) (string, error) {
				if p == pathBin {
					return "1.57.2", nil
				}
				return "1.33.0", nil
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
		writeFakeExecutable(t, staleManaged, "1.33.0")

		pathDir := t.TempDir()
		pathBin := filepath.Join(pathDir, binName)
		writeFakeExecutable(t, pathBin, "1.55.0")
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

	t.Run("PATH binary with failing version probe fails closed", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("GONEAT_HOME", tmpHome)
		t.Setenv("GONEAT_TOOL_SYFT", "")

		pathDir := t.TempDir()
		pathBin := filepath.Join(pathDir, binName)
		writeFakeExecutable(t, pathBin, "unknown")
		t.Setenv("PATH", pathDir)

		_, err := ResolveBinary("syft", ResolveOptions{
			AllowPath:      true,
			MinimumVersion: "1.57.2",
			VersionDetector: func(p string) (string, error) {
				return "", errors.New("probe failed")
			},
		})
		if err == nil {
			t.Fatal("expected fail-closed error when PATH version detection fails")
		}
	})

	t.Run("mislabelled managed directory and invalid label fail closed", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("GONEAT_HOME", tmpHome)
		t.Setenv("GONEAT_TOOL_SYFT", "")

		mislabelled := filepath.Join(tmpHome, "tools", "bin", "syft@9.9.9", binName)
		invalidLabel := filepath.Join(tmpHome, "tools", "bin", "syft@latest", binName)
		writeFakeExecutable(t, mislabelled, "1.33.0")
		writeFakeExecutable(t, invalidLabel, "1.57.2")

		_, err := ResolveBinary("syft", ResolveOptions{
			AllowPath:      false,
			MinimumVersion: "1.57.2",
			VersionDetector: func(p string) (string, error) {
				return "1.33.0", nil
			},
		})
		if err == nil {
			t.Fatal("expected error when managed binary reports version below minimum")
		}
	})

	t.Run("env override below minimum fails closed", func(t *testing.T) {
		tmpDir := t.TempDir()
		overrideBin := filepath.Join(tmpDir, binName)
		writeFakeExecutable(t, overrideBin, "1.33.0")
		t.Setenv("GONEAT_TOOL_SYFT", overrideBin)

		_, err := ResolveBinary("syft", ResolveOptions{
			EnvOverride:    "GONEAT_TOOL_SYFT",
			AllowPath:      false,
			MinimumVersion: "1.57.2",
			VersionDetector: func(p string) (string, error) {
				return "1.33.0", nil
			},
		})
		if err == nil {
			t.Fatal("expected error when env override is below minimum_version")
		}
		if !strings.Contains(err.Error(), "1.57.2") {
			t.Fatalf("expected error to name minimum 1.57.2, got: %v", err)
		}
	})

	t.Run("MinimumVersionForTool walks parent directories from subdirectory", func(t *testing.T) {
		root := t.TempDir()
		sub := filepath.Join(root, "a", "b")
		if err := os.MkdirAll(filepath.Join(root, ".goneat"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(sub, 0o750); err != nil {
			t.Fatal(err)
		}
		yamlCfg := "tools:\n  syft:\n    name: syft\n    minimum_version: \"2.0.0\"\n"
		if err := os.WriteFile(filepath.Join(root, ".goneat", "tools.yaml"), []byte(yamlCfg), 0o600); err != nil {
			t.Fatal(err)
		}
		orig, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chdir(orig) })
		if err := os.Chdir(sub); err != nil {
			t.Fatal(err)
		}
		if got := MinimumVersionForTool("syft"); got != "2.0.0" {
			t.Fatalf("MinimumVersionForTool(syft) from subdir = %q, want 2.0.0", got)
		}
	})
}
