package novelcontent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDecodeSampleFile(t *testing.T) {
	path := filepath.Join("testdata", "sample_chapter.data")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("sample file missing: %v", err)
	}
	out, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	if !strings.Contains(text, "小说") && !strings.Contains(text, "<") {
		t.Fatalf("expected decoded chinese or html, got prefix %q", text[:min(80, len(text))])
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
