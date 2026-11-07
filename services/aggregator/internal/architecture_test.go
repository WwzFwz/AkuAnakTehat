package internal_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// forbidden lists what the inner layers must never import: adapters, workers, and
// the technology libraries that only adapters may use.
var forbidden = []string{
	"example.com/akuanaktehat/aggregator/internal/adapter",
	"example.com/akuanaktehat/aggregator/internal/worker",
	"example.com/akuanaktehat/aggregator/cmd",
	"github.com/jackc/pgx",
	"github.com/twmb/franz-go",
	"github.com/golang-migrate",
	"github.com/prometheus",
	"go.opentelemetry.io",
}

func TestInnerLayersDependOnlyInward(t *testing.T) {
	for _, layer := range []string{"domain", "application"} {
		err := filepath.WalkDir(layer, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") {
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
