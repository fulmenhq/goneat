/*
Copyright © 2025 3 Leaps <info@3leaps.net>
*/
package assess

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/fulmenhq/goneat/pkg/format/finalizer"
)

func TestFormatRunner_WhitespaceConsistency(t *testing.T) {
	// Create a temporary file with trailing whitespace
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test_whitespace.md")

	content := "This line has trailing spaces   \nThis line is fine\nAnother line with spaces   "
	err := os.WriteFile(testFile, []byte(content), 0644)
	if err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	// Test the shared detection function
	options := finalizer.NormalizationOptions{
		TrimTrailingWhitespace: true,
		EnsureEOF:              false,
	}

	if hasIssues, issues := finalizer.DetectWhitespaceIssues([]byte(content), options); !hasIssues {
		t.Error("Expected to detect whitespace issues, but none found")
	} else if len(issues) == 0 {
		t.Error("Expected whitespace issues to be reported")
	} else if !strings.Contains(strings.ToLower(issues[0].Description), "trailing whitespace") {
		t.Errorf("Expected trailing whitespace issue (case-insensitive), got: %v", issues)
	}
}

func TestFormatRunner_ConsistencyWithFormatCommand(t *testing.T) {
	// This test ensures that the assessment and format command detect the same issues
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test_consistency.md")

	content := "Line with trailing spaces   \nNormal line\nAnother line with spaces   \n"
	err := os.WriteFile(testFile, []byte(content), 0644)
	if err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	// Test assessment detection
	runner := NewFormatAssessmentRunner()
	result, err := runner.Assess(context.Background(), tmpDir, AssessmentConfig{
		IncludeFiles: []string{filepath.Base(testFile)},
	})
	if err != nil {
		t.Fatalf("Assessment failed: %v", err)
	}

	if len(result.Issues) == 0 {
		t.Error("Expected assessment to detect whitespace issues")
	}

	foundWhitespace := false
	for _, issue := range result.Issues {
		if strings.Contains(strings.ToLower(issue.Message), "trailing whitespace") {
			foundWhitespace = true
			break
		}
	}

	if !foundWhitespace {
		t.Error("Assessment should detect trailing whitespace issues")
	}

	// Test shared detection function
	options := finalizer.NormalizationOptions{
		TrimTrailingWhitespace: true,
		EnsureEOF:              false,
	}

	if hasIssues, _ := finalizer.DetectWhitespaceIssues([]byte(content), options); !hasIssues {
		t.Error("Shared detection function should detect whitespace issues")
	}
}

func TestFormatRunner_CheckMode_DetectsYAMLFormattingNeeds(t *testing.T) {
	if _, err := exec.LookPath("yamlfmt"); err != nil {
		t.Skip("yamlfmt not available")
	}

	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.yaml")
	content := "key: value # comment\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	runner := NewFormatAssessmentRunner()
	result, err := runner.Assess(context.Background(), tmpDir, AssessmentConfig{
		Mode:         AssessmentModeCheck,
		IncludeFiles: []string{filepath.Base(testFile)},
	})
	if err != nil {
		t.Fatalf("Assessment failed: %v", err)
	}

	foundYAMLFormattingIssue := false
	for _, issue := range result.Issues {
		if issue.File == testFile && issue.SubCategory == "yaml-format" {
			foundYAMLFormattingIssue = true
			break
		}
	}

	if !foundYAMLFormattingIssue {
		t.Fatalf("Expected YAML formatting issue for %s, got %+v", testFile, result.Issues)
	}
}

func TestFormatRunner_FixMode_AppliesYAMLFormatterChanges(t *testing.T) {
	if _, err := exec.LookPath("yamlfmt"); err != nil {
		t.Skip("yamlfmt not available")
	}

	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.yaml")
	original := "key: value # comment\n"
	if err := os.WriteFile(testFile, []byte(original), 0o644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	runner := NewFormatAssessmentRunner()
	if _, err := runner.Assess(context.Background(), tmpDir, AssessmentConfig{
		Mode:         AssessmentModeFix,
		IncludeFiles: []string{filepath.Base(testFile)},
	}); err != nil {
		t.Fatalf("Fix assessment failed: %v", err)
	}

	updated, err := os.ReadFile(testFile)
	if err != nil {
		t.Fatalf("Failed to read updated file: %v", err)
	}

	if string(updated) == original {
		t.Fatalf("Expected fix mode to rewrite YAML file, but content was unchanged: %q", string(updated))
	}
	if !strings.Contains(string(updated), "key: value  # comment") {
		t.Fatalf("Expected fix mode to normalize inline comment spacing, got %q", string(updated))
	}

	checkResult, err := runner.Assess(context.Background(), tmpDir, AssessmentConfig{
		Mode:         AssessmentModeCheck,
		IncludeFiles: []string{filepath.Base(testFile)},
	})
	if err != nil {
		t.Fatalf("Check assessment failed after fix: %v", err)
	}

	for _, issue := range checkResult.Issues {
		if issue.File == testFile && issue.SubCategory == "yaml-format" {
			t.Fatalf("Expected no YAML formatting issue after fix, got %+v", issue)
		}
	}
}

func TestFormatRunner_CheckMode_ReportsYAMLSyntaxIssues(t *testing.T) {
	if _, err := exec.LookPath("yamlfmt"); err != nil {
		t.Skip("yamlfmt not available")
	}

	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "broken.yaml")
	content := "key: [unterminated\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	runner := NewFormatAssessmentRunner()
	result, err := runner.Assess(context.Background(), tmpDir, AssessmentConfig{
		Mode:         AssessmentModeCheck,
		IncludeFiles: []string{filepath.Base(testFile)},
	})
	if err != nil {
		t.Fatalf("Assessment failed: %v", err)
	}

	foundSyntaxIssue := false
	for _, issue := range result.Issues {
		if issue.File == testFile && issue.SubCategory == "yaml-syntax" {
			foundSyntaxIssue = true
			break
		}
	}

	if !foundSyntaxIssue {
		t.Fatalf("Expected YAML syntax issue for %s, got %+v", testFile, result.Issues)
	}
}

func TestFormatRunner_CheckMode_DetectsMarkdownTableDrift(t *testing.T) {
	if _, err := exec.LookPath("prettier"); err != nil {
		t.Skip("prettier not available")
	}

	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "t.md")
	original := "# T\n\n| a | b |\n|--|--|\n| long cell here | x |\n"
	if err := os.WriteFile(testFile, []byte(original), 0o644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	runner := NewFormatAssessmentRunner()
	result, err := runner.Assess(context.Background(), tmpDir, AssessmentConfig{
		Mode:         AssessmentModeCheck,
		IncludeFiles: []string{filepath.Base(testFile)},
	})
	if err != nil {
		t.Fatalf("Assessment failed: %v", err)
	}

	found := false
	for _, issue := range result.Issues {
		if issue.File == testFile && issue.SubCategory == "markdown-format" {
			found = true
			if issue.Severity != SeverityMedium {
				t.Fatalf("Expected medium severity, got %s", issue.Severity)
			}
		}
	}
	if !found {
		t.Fatalf("Expected markdown-format issue for %s, got %+v", testFile, result.Issues)
	}

	after, err := os.ReadFile(testFile)
	if err != nil {
		t.Fatalf("Failed to read test file: %v", err)
	}
	if string(after) != original {
		t.Fatalf("Check mode must not modify the file, got %q", string(after))
	}
}

func TestFormatRunner_FixMode_FormatsMarkdownTable(t *testing.T) {
	if _, err := exec.LookPath("prettier"); err != nil {
		t.Skip("prettier not available")
	}

	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "t.md")
	original := "# T\n\n| a | b |\n|--|--|\n| long cell here | x |\n"
	if err := os.WriteFile(testFile, []byte(original), 0o644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	runner := NewFormatAssessmentRunner()
	if _, err := runner.Assess(context.Background(), tmpDir, AssessmentConfig{
		Mode:         AssessmentModeFix,
		IncludeFiles: []string{filepath.Base(testFile)},
	}); err != nil {
		t.Fatalf("Fix assessment failed: %v", err)
	}

	updated, err := os.ReadFile(testFile)
	if err != nil {
		t.Fatalf("Failed to read updated file: %v", err)
	}
	if !strings.Contains(string(updated), "| long cell here | x   |") {
		t.Fatalf("Expected fix mode to align the table, got %q", string(updated))
	}

	checkResult, err := runner.Assess(context.Background(), tmpDir, AssessmentConfig{
		Mode:         AssessmentModeCheck,
		IncludeFiles: []string{filepath.Base(testFile)},
	})
	if err != nil {
		t.Fatalf("Check assessment failed after fix: %v", err)
	}
	for _, issue := range checkResult.Issues {
		if issue.File == testFile {
			t.Fatalf("Expected no issue after fix, got %+v", issue)
		}
	}
}

func TestFormatRunner_CheckMode_DetectsJSONDrift(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "data.json")
	if err := os.WriteFile(testFile, []byte("{\"a\":1,\n\"b\":[1,2]}\n"), 0o644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	runner := NewFormatAssessmentRunner()
	result, err := runner.Assess(context.Background(), tmpDir, AssessmentConfig{
		Mode:         AssessmentModeCheck,
		IncludeFiles: []string{filepath.Base(testFile)},
	})
	if err != nil {
		t.Fatalf("Assessment failed: %v", err)
	}
	for _, issue := range result.Issues {
		if issue.File == testFile && issue.SubCategory == "json-format" {
			return
		}
	}
	t.Fatalf("Expected json-format issue for %s, got %+v", testFile, result.Issues)
}

func TestFormatRunner_CheckMode_ReportsJSONSyntaxAsMedium(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "broken.json")
	if err := os.WriteFile(testFile, []byte("{\"a\": [1,\n"), 0o644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	runner := NewFormatAssessmentRunner()
	result, err := runner.Assess(context.Background(), tmpDir, AssessmentConfig{
		Mode:         AssessmentModeCheck,
		IncludeFiles: []string{filepath.Base(testFile)},
	})
	if err != nil {
		t.Fatalf("Assessment failed: %v", err)
	}
	for _, issue := range result.Issues {
		if issue.File == testFile && issue.SubCategory == "json-syntax" {
			if issue.Severity != SeverityMedium {
				t.Fatalf("Expected medium severity, got %s", issue.Severity)
			}
			return
		}
	}
	t.Fatalf("Expected json-syntax issue for %s, got %+v", testFile, result.Issues)
}

func TestFormatRunner_CheckMode_ManyFilesInParallel(t *testing.T) {
	tmpDir := t.TempDir()
	var include, want []string
	for i := 0; i < 24; i++ {
		name := fmt.Sprintf("f%02d.json", i)
		content := "{\n  \"a\": 1\n}\n"
		if i%3 == 0 {
			content = "{\"a\":1}\n"
			want = append(want, filepath.Join(tmpDir, name))
		}
		if err := os.WriteFile(filepath.Join(tmpDir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		include = append(include, name)
	}

	runner := NewFormatAssessmentRunner()
	result, err := runner.Assess(context.Background(), tmpDir, AssessmentConfig{
		Mode:         AssessmentModeCheck,
		IncludeFiles: include,
	})
	if err != nil {
		t.Fatalf("Assessment failed: %v", err)
	}

	var got []string
	for _, issue := range result.Issues {
		if issue.SubCategory == "json-format" {
			got = append(got, issue.File)
		}
	}
	sort.Strings(got)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("json-format files = %v, want %v", got, want)
	}
}
