package postgres

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestEveryStatementPreparesOnTheMigratedSchema asks PostgreSQL to plan each sql*
// constant of this package. Fakes cannot catch a column that does not exist or a
// parameter whose type PostgreSQL deduces two ways, which once kept every adapter
// source status from being stored. Set AGGREGATOR_TEST_DATABASE_URL to a migrated
// shard to run it; nothing is written, because every statement is only prepared.
func TestEveryStatementPreparesOnTheMigratedSchema(t *testing.T) {
	url := os.Getenv("AGGREGATOR_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("AGGREGATOR_TEST_DATABASE_URL is not set")
	}
	statements := sqlConstants(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer conn.Close(context.Background())

	for name, statement := range statements {
		if _, err := conn.Prepare(ctx, name, statement); err != nil {
			t.Errorf("%s does not prepare: %v", name, err)
		}
	}

	if len(statements) == 0 {
		t.Fatal("found no sql constants")
	}
}

// sqlConstants returns every string constant named sql* in the non-test files.
func sqlConstants(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, file := range files {
		if !strings.HasSuffix(file, "_test.go") {
			collectSQL(t, file, found)
		}
	}
	return found
}

func collectSQL(t *testing.T, file string, found map[string]string) {
	t.Helper()
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", file, err)
	}
	ast.Inspect(parsed, func(node ast.Node) bool {
		spec, ok := node.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, name := range spec.Names {
			if literal, isString := stringLiteral(spec, i); isString && strings.HasPrefix(name.Name, "sql") {
				found[name.Name] = literal
			}
		}
		return false
	})
}

func stringLiteral(spec *ast.ValueSpec, index int) (string, bool) {
	if index >= len(spec.Values) {
		return "", false
	}
	literal, ok := spec.Values[index].(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(literal.Value)
	return value, err == nil
}
