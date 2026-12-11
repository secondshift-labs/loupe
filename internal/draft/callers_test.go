package draft

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Reinstate, Recalibrate and Rewrite are the human's moves in the review interface. The command line MUST NOT reach
// them, since --by is self-reported there and an agent could pass for the human. Test files are skipped, since they
// drive the mutators directly.
func TestOnlyTheReviewInterfaceNamesTheHumanOnlyMutators(t *testing.T) {
	root := filepath.Join("..", "..")
	named := regexp.MustCompile(`\bdraft\.(Reinstate|Recalibrate|Rewrite)\b`)
	scanned := 0
	err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			if path != root && (strings.HasPrefix(e.Name(), ".") || e.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		scanned++
		if rel = filepath.ToSlash(rel); !strings.HasPrefix(rel, "internal/tui/") {
			for _, m := range named.FindAll(data, -1) {
				t.Errorf("%s names %s, which only the review interface may call", rel, m)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned == 0 {
		t.Fatal("no Go files found")
	}
}
