package core

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every emoji the code asks for must have a fallback, so replies never start with a blank.
func TestEveryUsedEmojiHasAFallback(t *testing.T) {
	used := regexp.MustCompile(`(?:Emojis\.Get\("|\{e:|")(fenrir(?:_[a-z_]+)?)(?:"|\})`)
	seen := map[string]bool{}
	_ = filepath.Walk("..", func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !(strings.HasSuffix(path, ".go") || strings.HasSuffix(path, ".json")) || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, _ := os.ReadFile(path)
		for _, m := range used.FindAllStringSubmatch(string(raw), -1) {
			seen[m[1]] = true
		}
		return nil
	})
	if len(seen) == 0 {
		t.Fatal("found no emoji references; is the pattern wrong?")
	}
	for name := range seen {
		if _, ok := fallbackEmojis[name]; !ok {
			t.Errorf("emoji %q has no fallback", name)
		}
	}
}
