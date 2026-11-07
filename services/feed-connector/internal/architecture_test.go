package internal_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// inner lists the packages that hold the rules of this service. They must not reach
// outward to adapters, the entrypoint, or technology libraries; only adapters may.
var inner = []string{"relay", "sse", "health"}

var forbidden = []string{
	"example.com/akuanaktehat/feed-connector/internal/feed",
	"example.com/akuanaktehat/feed-connector/internal/kafka",
	"example.com/akuanaktehat/feed-connector/internal/pump",
	"example.com/akuanaktehat/feed-connector/internal/httpapi",
	"example.com/akuanaktehat/feed-connector/internal/observability",
	"example.com/akuanaktehat/feed-connector/internal/config",
	"example.com/akuanaktehat/feed-connector/cmd",
	"github.com/twmb/franz-go",
	"github.com/prometheus",
	"go.opentelemetry.io",
	"net/http",
	"database/sql",
	"modernc.org/sqlite",
}

func TestInnerPackagesDependOnlyInward(t *testing.T) {
	for _, dir := range inner {
		err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			checkImports(t, path)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func checkImports(t *testing.T, path string) {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range file.Imports {
		imported := strings.Trim(spec.Path.Value, `"`)
		for _, prefix := range forbidden {
			if strings.HasPrefix(imported, prefix) {
				t.Errorf("%s imports %s", path, imported)
			}
		}
	}
}
