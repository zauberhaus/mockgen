// Copyright 2026 Zauberhaus
// Licensed to Zauberhaus under one or more agreements.
// Zauberhaus licenses this file to you under the Apache 2.0 License.
// See the LICENSE file in the project root for more information.
// cspell:words mockdep nosec stdlib

package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// These tests generate mocks in other build environments and check that the
// result compiles. Like TestGeneratedCodeCompiles, they run offline.

const gomockMod = "go.uber.org/mock"

// gomockModule writes a go.mod for module path that requires gomock (and the
// given extra lines), and copies this repository's go.sum next to it.
func gomockModule(t *testing.T, dir, path, extra string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "go.mod"), fmt.Sprintf(
		"module %s\n\ngo 1.27\n\nrequire %s %s\n%s", path, gomockMod, requiredVersion(t, gomockMod), extra))
	sum, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "go.sum"), string(sum))
}

func mustRun(t *testing.T, args ...string) {
	t.Helper()
	if err := run(append([]string{"mockgen"}, args...), io.Discard, io.Discard); err != nil {
		t.Fatalf("mockgen %s: %v", strings.Join(args, " "), err)
	}
}

func TestVendor(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	root := t.TempDir()
	dep, app := filepath.Join(root, "dep"), filepath.Join(root, "app")
	writeFile(t, filepath.Join(dep, "go.mod"), "module example.com/dep\n\ngo 1.27\n")
	writeFile(t, filepath.Join(dep, "dep.go"), `package dep

type Item struct{ ID int }

type Store[T any] interface {
	Load(id int) (T, error)
}
`)
	gomockModule(t, app, "example.com/app", "require example.com/dep v0.0.0\n\nreplace example.com/dep => ../dep\n")
	writeFile(t, filepath.Join(app, "app.go"), `package app

import (
	"example.com/dep"
	_ "go.uber.org/mock/gomock" // vendor gomock for the mocks
)

type Items interface {
	dep.Store[dep.Item]
	Put(dep.Item) error
}
`)
	t.Chdir(app)
	goCmd(t, "mod", "tidy")
	goCmd(t, "mod", "vendor")
	// From here on, example.com/dep only exists in vendor/.
	if err := os.RemoveAll(dep); err != nil {
		t.Fatal(err)
	}

	mustRun(t, "-destination", "mocks/m.go", "-package", "mocks", ".", "Items,DepItems=dep.Store[dep.Item]")
	mustRun(t, "-destination", "mocks/dep/m.go", "-package", "mockdep", "example.com/dep", "Store")
	writeFile(t, "mocks/conform_test.go", `package mocks

import (
	"example.com/app"
	"example.com/dep"
	"example.com/app/mocks/dep"
)

var (
	_ app.Items            = (*MockItems)(nil)
	_ dep.Store[dep.Item]  = (*MockDepItems)(nil)
	_ dep.Store[int]       = (*mockdep.MockStore[int])(nil)
)
`)
	src, err := os.ReadFile("mocks/m.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), "vendor/") {
		t.Errorf("mock imports a vendor path:\n%s", src)
	}
	goCmd(t, "vet", "./...")
}

func TestGOPATH(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	gomockDir := moduleDir(t, gomockMod)
	gopath := t.TempDir()
	copyTree(t, filepath.Join(gomockDir, "gomock"), filepath.Join(gopath, "src", gomockMod, "gomock"))
	pkgDir := filepath.Join(gopath, "src", "example.com", "p")
	writeFile(t, filepath.Join(pkgDir, "p.go"), `package p

type Thing struct{}

type Repo[T any] interface {
	Get() (T, error)
}

type Svc interface {
	Do(Thing) error
}
`)
	t.Setenv("GO111MODULE", "off")
	t.Setenv("GOPATH", gopath)
	t.Setenv("GOFLAGS", "")
	t.Chdir(pkgDir)

	mustRun(t, "-destination", "mocks/m.go", "-package", "mocks", ".", "Svc,Repo,IntRepo=Repo[int]")
	// Into the package itself: the import path comes from GOPATH, so the
	// mock must not import its own package.
	mustRun(t, "-destination", "mock_p.go", "-package", "p", ".", "Svc")
	src, err := os.ReadFile("mock_p.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), `"example.com/p"`) {
		t.Errorf("mock imports its own package:\n%s", src)
	}
	writeFile(t, "conform_test.go", "package p\n\nvar _ Svc = (*MockSvc)(nil)\n")
	writeFile(t, "mocks/conform_test.go", `package mocks

import "example.com/p"

var (
	_ p.Svc       = (*MockSvc)(nil)
	_ p.Repo[int] = (*MockRepo[int])(nil)
	_ p.Repo[int] = (*MockIntRepo)(nil)
)
`)
	goCmd(t, "vet", "./...")
}

func TestCgo(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	if out, err := exec.Command("go", "env", "CGO_ENABLED").Output(); err != nil || strings.TrimSpace(string(out)) != "1" {
		t.Skip("cgo is not available")
	}
	dir := t.TempDir()
	gomockModule(t, dir, "example.com/cg", "")
	writeFile(t, filepath.Join(dir, "cg.go"), `package cg

// #include <stdlib.h>
import "C"

import _ "go.uber.org/mock/gomock"

// Plain uses only Go types.
type Plain[T any] interface {
	Len(T) int
}

// CTyped uses a C type.
type CTyped interface {
	Size() C.size_t
}

func Abs(n int) int { return int(C.abs(C.int(n))) }
`)
	t.Chdir(dir)

	// Without cgo, the package has no files, or only test files.
	cgoDisabled := func(t *testing.T) {
		t.Setenv("CGO_ENABLED", "0")
		_, _, err := mockgen(t, ".", "Plain")
		if err == nil || !strings.Contains(err.Error(), "CGO_ENABLED=1") {
			t.Errorf("error = %v; want a hint about cgo", err)
		}
	}
	t.Run("cgo disabled", cgoDisabled)

	mustRun(t, "-destination", "mocks/m.go", "-package", "mocks", ".", "Plain")
	// C types can only be named in their own package.
	_, _, err := mockgen(t, "-package", "mocks", ".", "CTyped")
	if err == nil || !strings.Contains(err.Error(), "uses the cgo type C.size_t, which only package example.com/cg can refer to") {
		t.Errorf("C type in another package: %v", err)
	}
	mustRun(t, "-destination", "mock_cg.go", "-package", "cg", ".", "CTyped")
	src, err := os.ReadFile("mock_cg.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "import \"C\"\n") || !strings.Contains(string(src), ") Size() C.size_t {") {
		t.Errorf("mock does not use C.size_t:\n%s", src)
	}
	writeFile(t, "conform_test.go", "package cg\n\nvar _ CTyped = (*MockCTyped)(nil)\n")
	writeFile(t, "mocks/conform_test.go", "package mocks\n\nimport \"example.com/cg\"\n\nvar _ cg.Plain[string] = (*MockPlain[string])(nil)\n")
	goCmd(t, "vet", "./...")

	// The mock in the package is a cgo file, so without cgo it is left out
	// along with the package's other cgo files instead of breaking the build.
	t.Run("cgo disabled with mocks", cgoDisabled)
}

// moduleDir returns the directory of a module in the module cache.
func moduleDir(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", path).Output()
	if err != nil {
		t.Fatalf("go list -m %s: %v", path, err)
	}
	return strings.TrimSpace(string(out))
}

// copyTree copies the regular files under src to dst.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path) // #nosec G304 -- path comes from walking src
		if err != nil {
			return err
		}
		writeFile(t, filepath.Join(dst, rel), string(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
