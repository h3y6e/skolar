package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSuites(t *testing.T) {
	t.Run("interop のテストを読むとき、suites はすべてのテスト関数をちょうど 1 回ずつ対応させる", func(t *testing.T) {
		// Arrange
		files, err := filepath.Glob(filepath.Join("..", "*_test.go"))
		if err != nil {
			t.Fatal(err)
		}

		var tests []string

		for _, f := range files {
			parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}

			for _, d := range parsed.Decls {
				if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") && fn.Name.Name != "TestMain" {
					tests = append(tests, fn.Name.Name)
				}
			}
		}

		// Act
		registered := slices.Sorted(maps.Keys(suites))

		// Assert
		if slices.Sort(tests); !slices.Equal(tests, registered) {
			t.Errorf("interop のテスト %v と suites %v が一致しない", tests, registered)
		}
	})
}
