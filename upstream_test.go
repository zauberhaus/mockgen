// Copyright 2026 Zauberhaus
// Licensed to Zauberhaus under one or more agreements.
// Zauberhaus licenses this file to you under the Apache 2.0 License.
// See the LICENSE file in the project root for more information.

package main

import (
	"bytes"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

var updateUpstream = flag.Bool("update-upstream", false,
	"regenerate testdata/upstream with the go.uber.org/mock/mockgen version in go.mod")

// upstreamCases are inputs that upstream mockgen handles. For these, this
// tool must produce exactly the same output.
var upstreamCases = []struct {
	name string
	dir  string // directory to run in, relative to the repository root
	args []string
}{
	{"e2e", "internal/e2e", []string{".", "Plain,Repo,Cache,Calc,UserRepo,Tree,Node,File"}},
	{"e2e_typed", "internal/e2e", []string{"-typed", ".", "Plain,Repo,Cache,Tree"}},
	{"e2e_names", "internal/e2e", []string{"-mock_names", "Plain=Fake,Repo=FakeRepo", "-package", "fakes", ".", "Plain,Repo"}},
	{"e2e_options", "internal/e2e", []string{"-build_constraint", "!race", "-write_package_comment=false", "-write_source_comment=false", ".", "Plain"}},
	{"sql_driver", ".", []string{"database/sql/driver", "Conn,Driver,Rows,Stmt"}},
	{"net_http", ".", []string{"net/http", "Handler,RoundTripper,ResponseWriter"}},
	{"io_typed", ".", []string{"-typed", "io", "Reader,Writer,ReadWriteCloser"}},
	{"context", ".", []string{"context", "Context"}},
}

// TestUpstreamParity compares the output with that of upstream mockgen,
// kept in testdata/upstream.
func TestUpstreamParity(t *testing.T) {
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range upstreamCases {
		t.Run(tc.name, func(t *testing.T) {
			golden := filepath.Join(root, "testdata", "upstream", tc.name+".go.txt")
			args := append([]string{"-write_command_comment=false"}, tc.args...)

			if *updateUpstream {
				cmd := exec.Command("go", append([]string{"run", "go.uber.org/mock/mockgen"}, args...)...)
				cmd.Dir = filepath.Join(root, tc.dir)
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("upstream mockgen: %v\n%s", err, stderr.String())
				}
				writeFile(t, golden, string(out))
			}

			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (run go test -run TestUpstreamParity -update-upstream)", err)
			}
			t.Chdir(filepath.Join(root, tc.dir))
			var got bytes.Buffer
			if err := run(append([]string{"mockgen"}, args...), &got, &bytes.Buffer{}); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.Bytes(), want) {
				t.Errorf("output differs from upstream mockgen (%s)", golden)
				gotFile := filepath.Join(t.TempDir(), "got.go")
				writeFile(t, gotFile, got.String())
				if diff, _ := exec.Command("diff", "-u", golden, gotFile).CombinedOutput(); len(diff) > 0 {
					t.Log("\n" + string(diff))
				}
			}
		})
	}
}
