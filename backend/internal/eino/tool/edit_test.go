package tool

import (
	"testing"
)

func TestSimpleReplacer_ExactMatch(t *testing.T) {
	content := `func main() {
    fmt.Println("hello world")
}`
	oldStr := `fmt.Println("hello world")`
	newStr := `fmt.Println("hi")`

	result, err := Replace(content, oldStr, newStr, false)
	if err != nil {
		t.Fatalf("Replace failed: %v", err)
	}
	if len(result) == len(content) {
		t.Error("Content was not modified")
	}
	t.Logf("Result: %s", result)
}

func TestLineTrimmedReplacer_IndentDiff(t *testing.T) {
	content := `func main() {
        fmt.Println("hello")
}`
	oldStr := `    fmt.Println("hello")`
	newStr := `    fmt.Println("world")`

	result, err := Replace(content, oldStr, newStr, false)
	if err != nil {
		t.Fatalf("Replace failed: %v", err)
	}
	t.Logf("Result: %s", result)
}

func TestContextAwareReplacer_PartialMatch(t *testing.T) {
	content := `line1
line2
target line with some text
line4
line5
line6`
	oldStr := `line2
target line with something different
line4`
	newStr := `line2
UPDATED
line4`

	result, err := Replace(content, oldStr, newStr, false)
	if err != nil {
		t.Logf("Soft error (expected): %v", err)
	} else {
		t.Logf("Result: %s", result)
	}
}

func TestReplaceAll(t *testing.T) {
	content := `foo bar foo bar`
	oldStr := `foo`
	newStr := `baz`

	result, err := Replace(content, oldStr, newStr, true)
	if err != nil {
		t.Fatalf("Replace failed: %v", err)
	}
	expected := `baz bar baz bar`
	if result != expected {
		t.Errorf("Expected %q, got %q", expected, result)
	}
}

func TestNoMatchError(t *testing.T) {
	content := `hello world`
	oldStr := `definitely not present`
	newStr := `whatever`

	_, err := Replace(content, oldStr, newStr, false)
	if err == nil {
		t.Error("Expected error for no match")
	}
	t.Logf("Got expected error: %v", err)
}
