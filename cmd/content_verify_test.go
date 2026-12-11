package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVerifyTargetIgnoresFreshCheckoutFileMode(t *testing.T) {
	tmp := t.TempDir()
	srcDir := filepath.Join(tmp, "src")
	dstDir := filepath.Join(tmp, "dst")
	if err := os.MkdirAll(srcDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dstDir, 0o750); err != nil {
		t.Fatal(err)
	}

	srcFile := filepath.Join(srcDir, "doc.md")
	dstFile := filepath.Join(dstDir, "doc.md")
	content := []byte("# hello\n")
	if err := os.WriteFile(srcFile, content, 0o644); err != nil {
		t.Fatal(err)
	}
	// Simulate a fresh git checkout where tracked files have 0644 instead of 0640.
	if err := os.WriteFile(dstFile, content, 0o644); err != nil {
		t.Fatal(err)
	}

	items := []contentItem{{Path: srcFile, Rel: "doc.md"}}
	missing, changed, extra, err := verifyTarget(dstDir, items)
	if err != nil {
		t.Fatalf("verifyTarget returned error: %v", err)
	}
	if len(missing) != 0 || len(changed) != 0 || len(extra) != 0 {
		t.Fatalf("expected clean verify on 0644 checkout, got missing=%v changed=%v extra=%v", missing, changed, extra)
	}

	// Differing bytes must still be flagged as changed.
	if err := os.WriteFile(dstFile, []byte("# drifted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, changed, _, err = verifyTarget(dstDir, items)
	if err != nil {
		t.Fatalf("verifyTarget returned error: %v", err)
	}
	if len(changed) != 1 || changed[0] != "doc.md" {
		t.Fatalf("expected changed=[doc.md], got %v", changed)
	}
}
