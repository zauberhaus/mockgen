// Copyright 2026 Zauberhaus
// Licensed to Zauberhaus under one or more agreements.
// Zauberhaus licenses this file to you under the Apache 2.0 License.
// See the LICENSE file in the project root for more information.

package loader

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSameFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.go")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "b.go")
	if err := os.Symlink(file, link); err != nil {
		t.Skip("symlinks not supported:", err)
	}
	switch {
	case !sameFile(file, file):
		t.Error("a file is not the same as itself")
	case !sameFile(file, link):
		t.Error("a symlink is not the same as its target")
	case sameFile(file, filepath.Join(dir, "missing.go")):
		t.Error("a missing file is the same as an existing one")
	}
}

func TestFilterTestVariants(t *testing.T) {
	if got := filterTestVariants(nil); got != nil {
		t.Errorf("got %v", got)
	}
}

func TestCamel(t *testing.T) {
	for in, want := range map[string]string{
		"*model.Pair[string, []byte]": "ModelPairStringByte",
		"map[k]v":                     "MapKV",
		"":                            "",
	} {
		if got := camel(in); got != want {
			t.Errorf("camel(%q) = %q; want %q", in, got, want)
		}
	}
}
