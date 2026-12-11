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

func TestParseBinaryVersionOutput(t *testing.T) {
	valid := []struct {
		name   string
		output string
		want   string
	}{
		{"syft kv", "Application:   syft\nVersion:       1.57.2\nBuildDate:     2026-11-16T19:32:58Z\n", "1.57.2"},
		{"json", `{"application":"syft","version":"1.57.2"}`, "1.57.2"},
		{"prerelease kv", "Version: 1.57.2-rc.1\n", "1.57.2-rc.1"},
		{"prerelease double dash preserved", "Version: 1.57.2--\n", "1.57.2--"},
		{"single line", "v3.15.0\n", "v3.15.0"},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			got, err := parseBinaryVersionOutput(tc.output)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}

	invalid := []struct {
		name   string
		output string
	}{
		{"empty", ""},
		{"trailing single dash", "Version: 1.57.2-\n"},
		{"four segments", "Version: 1.57.2.1\n"},
		{"single line trailing dash", "syft 1.57.2-\n"},
		{"single line four segments", "syft 1.57.2.1\n"},
		{"ambiguous multiline without Version field", "SchemaVersion: 16.1.13\nOther: 1.57.2\n"},
		{"json invalid semver", `{"version":"1.57.2-"}`},
		{"json duplicate version key", `{"version":"1.57.2-rc.1","version":"1.57.2"}`},
		{"json case-colliding version keys", `{"version":"1.57.1","Version":"1.57.2"}`},
		{"json null version", `{"version":null}`},
		{"json trailing document", `{"version":"1.57.2"}{"version":"1.57.2"}`},
	}
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			if got, err := parseBinaryVersionOutput(tc.output); err == nil {
				t.Fatalf("expected error for %q, got %q", tc.output, got)
			}
		})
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

	if runtime.GOOS != "windows" {
		t.Run("default detector rejects malformed and prerelease versions across tiers", func(t *testing.T) {
			tmpHome := t.TempDir()
			t.Setenv("GONEAT_HOME", tmpHome)

			// 1. Env override reporting malformed 1.57.2-- must fail closed
			envDir := t.TempDir()
			badEnv := filepath.Join(envDir, binName)
			writeFakeExecutable(t, badEnv, "1.57.2--")
			t.Setenv("GONEAT_TOOL_SYFT", badEnv)
			if _, err := ResolveBinary("syft", ResolveOptions{
				EnvOverride:    "GONEAT_TOOL_SYFT",
				AllowPath:      false,
				MinimumVersion: "1.57.2",
			}); err == nil {
				t.Fatal("expected env override reporting 1.57.2-- to fail closed")
			}
			t.Setenv("GONEAT_TOOL_SYFT", "")

			// 2. Managed reporting prerelease 1.57.2-rc.1 and PATH reporting 1.57.2.1 both fail closed
			managedBin := filepath.Join(tmpHome, "tools", "bin", "syft@1.57.2", binName)
			writeFakeExecutable(t, managedBin, "1.57.2-rc.1")
			pathDir := t.TempDir()
			pathBin := filepath.Join(pathDir, binName)
			writeFakeExecutable(t, pathBin, "1.57.2.1")
			t.Setenv("PATH", pathDir)
			if _, err := ResolveBinary("syft", ResolveOptions{
				AllowPath:      true,
				MinimumVersion: "1.57.2",
			}); err == nil {
				t.Fatal("expected managed prerelease and malformed PATH version to fail closed")
			}

			// 3. Qualifying PATH reporting valid 1.57.2 succeeds via default detector
			writeFakeExecutable(t, pathBin, "1.57.2")
			got, err := ResolveBinary("syft", ResolveOptions{
				AllowPath:      true,
				MinimumVersion: "1.57.2",
			})
			if err != nil {
				t.Fatalf("expected qualifying PATH binary to pass default detector, got: %v", err)
			}
			if got != pathBin {
				t.Fatalf("got %s, want %s", got, pathBin)
			}
		})
	}

	t.Run("MinimumVersionForTool walks parent directories and fails closed on malformed config", func(t *testing.T) {
		root := t.TempDir()
		sub := filepath.Join(root, "a", "b")
		if err := os.MkdirAll(filepath.Join(root, ".goneat"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(sub, 0o750); err != nil {
			t.Fatal(err)
		}
		yamlCfg := "scopes:\n  sbom:\n    description: SBOM tools\n    tools:\n      - syft\ntools:\n  syft:\n    name: syft\n    description: SBOM generator\n    kind: system\n    detect_command: syft version\n    version_scheme: semver\n    minimum_version: \"2.0.0\"\n"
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
		got, err := MinimumVersionForTool("syft")
		if err != nil {
			t.Fatalf("MinimumVersionForTool(syft) error: %v", err)
		}
		if got != "2.0.0" {
			t.Fatalf("MinimumVersionForTool(syft) from subdir = %q, want 2.0.0", got)
		}

		// Conflicting min_version and minimum_version must fail closed.
		conflictCfg := "scopes:\n  sbom:\n    description: SBOM tools\n    tools:\n      - syft\ntools:\n  syft:\n    name: syft\n    description: SBOM generator\n    kind: system\n    detect_command: syft version\n    min_version: \"1.0.0\"\n    minimum_version: \"2.0.0\"\n"
		if err := os.WriteFile(filepath.Join(root, ".goneat", "tools.yaml"), []byte(conflictCfg), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := MinimumVersionForTool("syft"); err == nil {
			t.Fatal("expected error when both min_version and minimum_version are set")
		}

		// Multi-document YAML must fail closed.
		multiDocCfg := yamlCfg + "---\ntools: {}\n"
		if err := os.WriteFile(filepath.Join(root, ".goneat", "tools.yaml"), []byte(multiDocCfg), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := MinimumVersionForTool("syft"); err == nil {
			t.Fatal("expected error when .goneat/tools.yaml contains multiple documents")
		}

		// Malformed tools.yaml must return an error instead of silently falling back to embedded defaults.
		if err := os.WriteFile(filepath.Join(root, ".goneat", "tools.yaml"), []byte("tools: [not-a-map\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := MinimumVersionForTool("syft"); err == nil {
			t.Fatal("expected error when .goneat/tools.yaml is malformed")
		}

		// A directory or dangling symlink at .goneat/tools.yaml must fail closed instead of falling back.
		if err := os.Remove(filepath.Join(root, ".goneat", "tools.yaml")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(root, ".goneat", "tools.yaml"), 0o750); err != nil {
			t.Fatal(err)
		}
		if _, err := MinimumVersionForTool("syft"); err == nil {
			t.Fatal("expected error when .goneat/tools.yaml is a directory")
		}
		if err := os.Remove(filepath.Join(root, ".goneat", "tools.yaml")); err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" {
			if err := os.Symlink(filepath.Join(root, "does-not-exist.yaml"), filepath.Join(root, ".goneat", "tools.yaml")); err != nil {
				t.Fatal(err)
			}
			if _, err := MinimumVersionForTool("syft"); err == nil {
				t.Fatal("expected error when .goneat/tools.yaml is a dangling symlink")
			}
		}
	})

	t.Run("MinimumVersionForTool decodes all embedded foundation default groups", func(t *testing.T) {
		emptyDir := t.TempDir()
		orig, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chdir(orig) })
		if err := os.Chdir(emptyDir); err != nil {
			t.Fatal(err)
		}
		wantFloors := map[string]string{
			"jq":    "1.7.0",   // foundation_tools
			"biome": "2.0.0",   // typescript_tools
			"gosec": "2.18.0",  // security_tools
			"syft":  "1.57.2",  // sbom_tools
			"grype": "0.122.1", // sbom_tools
		}
		for tool, want := range wantFloors {
			got, err := MinimumVersionForTool(tool)
			if err != nil {
				t.Fatalf("MinimumVersionForTool(%s) error: %v", tool, err)
			}
			if got != want {
				t.Fatalf("MinimumVersionForTool(%s) = %q, want %q", tool, got, want)
			}
		}
	})
}
