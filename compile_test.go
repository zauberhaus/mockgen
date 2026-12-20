// Copyright 2026 Zauberhaus
// Licensed to Zauberhaus under one or more agreements.
// Zauberhaus licenses this file to you under the Apache 2.0 License.
// See the LICENSE file in the project root for more information.
// cspell:words GOPROXY modfile

package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
)

// TestGeneratedCodeCompiles generates mocks with each combination of options
// into a copy of the fixture module, and type-checks the result with go vet.
// The other tests check the text of the output; this one checks that the
// output is valid Go and that every mock implements its interface.
func TestGeneratedCodeCompiles(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go vet")
	}
	dir := copyFixture(t)
	writeFile(t, filepath.Join(dir, "go.mod"), fmt.Sprintf(
		"module example.com/mod\n\ngo 1.27\n\nrequire go.uber.org/mock %s\n", requiredVersion(t, "go.uber.org/mock")))
	sum, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "go.sum"), string(sum))
	t.Chdir(dir)

	all := "Empty,Templates,PtrOnly,Self,Mixed"
	for _, args := range [][]string{
		{"-destination", "mocks/all/m.go", "-package", "all", "-exclude_interfaces", "Expecter", "."},
		{"-destination", "mocks/imports/m.go", "-package", "imports", "-imports", "m=example.com/mod,tt=text/template,type=io", ".", all},
		{"-destination", "mocks/typed/m.go", "-package", "typed", "-typed", ".", all},
		{"-destination", "mocks/specs/m.go", "-package", "specs", ".", "PtrOnly[*int],Any[T interface{ *int }]=PtrOnly[T]"},
		{"-destination", "mocks/source/m.go", "-package", "source", "-source", "mod.go", "-exclude_interfaces", "Expecter"},
		// Into the source package: types unqualified, unexported methods implementable.
		{"-destination", "mock_mod.go", "-package", "mod", "-typed", ".", all},
	} {
		if err := run(append([]string{"mockgen"}, args...), io.Discard, io.Discard); err != nil {
			t.Fatalf("mockgen %v: %v", args, err)
		}
	}

	// Mocks in the source package implement even interfaces with unexported
	// methods; mocks elsewhere implement the rest.
	writeFile(t, "conform_test.go", `package mod

var (
	_ Empty            = (*MockEmpty)(nil)
	_ Templates        = (*MockTemplates)(nil)
	_ PtrOnly[*int]    = (*MockPtrOnly[*int])(nil)
	_ Self             = (*MockSelf)(nil)
	_ Mixed            = (*MockMixed)(nil)
)
`)
	writeFile(t, "mocks/conform_test.go", `package mocks

import (
	"example.com/mod"
	"example.com/mod/mocks/all"
	"example.com/mod/mocks/imports"
	"example.com/mod/mocks/source"
	"example.com/mod/mocks/specs"
	"example.com/mod/mocks/typed"
)

var (
	_ mod.Templates     = (*all.MockTemplates)(nil)
	_ mod.Self          = (*imports.MockSelf)(nil)
	_ mod.Templates     = (*imports.MockTemplates)(nil)
	_ mod.PtrOnly[*int] = (*typed.MockPtrOnly[*int])(nil)
	_ mod.Templates     = (*typed.MockTemplates)(nil)
	_ mod.PtrOnly[*int] = (*specs.MockPtrOnlyInt)(nil)
	_ mod.PtrOnly[*int] = (*specs.MockAny[*int])(nil)
	_ mod.Self          = (*source.MockSelf)(nil)
)
`)

	goCmd(t, "vet", "./...")
}

// goCmd runs the go command offline in the current directory, and fails the
// test if it fails. Modules come from the module cache or a vendor directory.
func goCmd(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off")
	if _, err := os.Stat("vendor"); err != nil && os.Getenv("GO111MODULE") != "off" {
		cmd.Env = append(cmd.Env, "GOFLAGS=-mod=mod")
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func requiredVersion(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	f, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range f.Require {
		if r.Mod.Path == path {
			return r.Mod.Version
		}
	}
	t.Fatalf("go.mod does not require %s", path)
	return ""
}

func writeFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
