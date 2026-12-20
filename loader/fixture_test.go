// Copyright 2026 Zauberhaus
// Licensed to Zauberhaus under one or more agreements.
// Zauberhaus licenses this file to you under the Apache 2.0 License.
// See the LICENSE file in the project root for more information.

package loader_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zauberhaus/mockgen/loader"
)

// mod is the fixture module in testdata/mod.
var mod = loader.Config{Dir: "../testdata/mod"}

func TestFixturePackage(t *testing.T) {
	pkg, err := loader.LoadPackage(mod, ".", []string{"Empty", "Templates", "PtrOnly"})
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Name != "mod" || pkg.PkgPath != "example.com/mod" || pkg.Types().Path() != "example.com/mod" {
		t.Errorf("got %s %s %v", pkg.Name, pkg.PkgPath, pkg.Types())
	}
	if n := len(pkg.Interfaces[0].Methods); n != 0 {
		t.Errorf("Empty has %d methods", n)
	}
}

func TestLoadTestFile(t *testing.T) {
	pkg, err := loader.LoadFile(mod, "../testdata/mod/mod_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(pkg.Interfaces) != 1 || pkg.Interfaces[0].Name != "Tested" {
		t.Fatalf("got %+v", pkg.Interfaces)
	}
}

// brokenModule writes a module with a package that compiles and one that
// doesn't. It is written at test time, not kept in testdata, so that editors
// don't report the deliberate error.
func brokenModule(t *testing.T) loader.Config {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"go.mod":           "module example.com/broken\n\ngo 1.27\n",
		"ok/ok.go":         "package ok\n\ntype I interface{ M() }\n",
		"broken/broken.go": "package broken\n\ntype I interface{ M() Undefined }\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return loader.Config{Dir: dir}
}

func TestLoadErrors(t *testing.T) {
	broken := brokenModule(t)
	tests := []struct {
		name string
		load func() error
		want string
	}{
		{"several packages", func() error {
			_, err := loader.LoadPackage(broken, "./...", nil)
			return err
		}, "expected 1 package, got 2"},
		{"type errors", func() error {
			_, err := loader.LoadPackage(broken, "./broken", nil)
			return err
		}, "undefined: Undefined"},
		{"missing file", func() error {
			_, err := loader.LoadFile(mod, "../testdata/mod/nope.go")
			return err
		}, "nope.go"},
		{"bad build flag", func() error {
			_, err := loader.LoadPackage(loader.Config{Dir: mod.Dir, BuildFlags: []string{"-nosuchflag"}}, ".", nil)
			return err
		}, "nosuchflag"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.load(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v; want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestFixtureSpecs(t *testing.T) {
	tests := []struct{ spec, want string }{
		{"S", "is not an interface"},
		{"F", "F is not a type"},
		{"Templates", ""},
		{"Repo=Templates", ""},
		{"X=Templates[int]", "not a generic type"},
		{"X=PtrOnly[template.Template]", "ambiguous"},
		{"X=PtrOnly[F]", "F is not a type"},
		{"X=PtrOnly[a.b.C]", "invalid spec"},
		{"X=PtrOnly[io.nope]", "undefined: io.nope"},
	}
	for _, tt := range tests {
		t.Run(tt.spec, func(t *testing.T) {
			_, err := loader.LoadPackage(mod, ".", []string{tt.spec})
			switch {
			case tt.want == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Fatalf("error = %v; want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestImportsDisambiguate(t *testing.T) {
	cfg := loader.Config{Dir: mod.Dir, Imports: map[string]string{"template": "html/template"}}
	if _, err := loader.LoadPackage(cfg, ".", []string{"X[T any]=PtrOnly[*int]"}); err != nil {
		t.Fatal(err)
	}
	cfg.Imports = map[string]string{"x": "net/http"}
	_, err := loader.LoadPackage(cfg, ".", []string{"X=PtrOnly[x.Client]"})
	if err == nil || !strings.Contains(err.Error(), "is not a dependency") {
		t.Fatalf("error = %v", err)
	}
}
