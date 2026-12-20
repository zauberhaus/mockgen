// Copyright 2026 Zauberhaus
// Licensed to Zauberhaus under one or more agreements.
// Zauberhaus licenses this file to you under the Apache 2.0 License.
// See the LICENSE file in the project root for more information.

package loader_test

import (
	"go/types"
	"strings"
	"testing"

	"github.com/zauberhaus/mockgen/loader"
)

const e2e = "github.com/zauberhaus/mockgen/internal/e2e"

func load(t *testing.T, specs ...string) *loader.Package {
	t.Helper()
	pkg, err := loader.LoadPackage(loader.Config{}, e2e, specs)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func params(iface *loader.Interface) string {
	var s []string
	for _, tp := range iface.TypeParams {
		s = append(s, tp.Obj().Name()+" "+types.TypeString(tp.Constraint(), func(p *types.Package) string { return p.Name() }))
	}
	return strings.Join(s, ", ")
}

func method(t *testing.T, iface *loader.Interface, name string) string {
	t.Helper()
	for _, m := range iface.Methods {
		if m.Name == name {
			return types.TypeString(m.Sig, func(p *types.Package) string { return p.Name() })
		}
	}
	t.Fatalf("%s has no method %s", iface.Name, name)
	return ""
}

func TestSpecs(t *testing.T) {
	tests := []struct {
		spec, name, source, params, method, sig string
	}{
		{"Repo", "Repo", "Repo", "T any", "All", "func() ([]T, error)"},
		{"IntRepo", "IntRepo", "IntRepo", "", "All", "func() ([]int, error)"},
		{"PairRepo", "PairRepo", "PairRepo", "K comparable", "All", "func() ([]model.Pair[K, int], error)"},
		{"Summer", "Summer", "Summer", "T ~int | ~float64", "Sum", "func(...T) T"},
		{"Repo[int]", "RepoInt", "Repo[int]", "", "Save", "func(ctx context.Context, items ...int) error"},
		{"Repo[*model.Pair[string, []byte]]", "RepoModelPairStringByte", "Repo[*model.Pair[string, []byte]]", "", "All", "func() ([]*model.Pair[string, []byte], error)"},
		{"Repo[map[string]chan<- int]", "RepoMapStringChanInt", "Repo[map[string]chan<- int]", "", "All", "func() ([]map[string]chan<- int, error)"},
		{"Fns=Repo[func(...int) (bool, error)]", "Fns", "Repo[func(...int) (bool, error)]", "", "All", "func() ([]func(...int) (bool, error), error)"},
		{"X=PairRepo[string]", "X", "PairRepo[string]", "", "All", "func() ([]model.Pair[string, int], error)"},
		{"SC[V any]=Cache[string, V]", "SC", "Cache[string, V]", "V any", "Put", "func(string, V)"},
		{"Sw[V ~int | ~int64]=Cache[V, []V]", "Sw", "Cache[V, []V]", "V ~int | ~int64", "Get", "func(key string) ([]V, error)"},
		{"P[T any, PT interface{*T; Reset()}]=Ptr[T, PT]", "P", "Ptr[T, PT]", "T any, PT interface{Reset(); *T}", "New", "func() PT"},
		{"Repo[[2]int]", "Repo2Int", "Repo[[2]int]", "", "All", "func() ([][2]int, error)"},
		{"Repo[(int)]", "RepoInt", "Repo[(int)]", "", "All", "func() ([]int, error)"},
		{"Repo[<-chan int]", "RepoChanInt", "Repo[<-chan int]", "", "All", "func() ([]<-chan int, error)"},
		{"Repo[chan int]", "RepoChanInt", "Repo[chan int]", "", "All", "func() ([]chan int, error)"},
		{"Repo[interface{}]", "RepoInterface", "Repo[interface{}]", "", "All", "func() ([]interface{}, error)"},
		{"Repo[struct{}]", "RepoStruct", "Repo[struct{}]", "", "All", "func() ([]struct{}, error)"},
		{"F=Repo[func(a, b int) (c error)]", "F", "Repo[func(a, b int) (c error)]", "", "All", "func() ([]func(a int, b int) (c error), error)"},
		{"I=Repo[interface{ M(int) bool }]", "I", "Repo[interface{ M(int) bool }]", "", "All", "func() ([]interface{M(int) bool}, error)"},
		{"U[T int | ~string]=Repo[T]", "U", "Repo[T]", "T int | ~string", "All", "func() ([]T, error)"},
		{"P1[T *int,]=Repo[T]", "P1", "Repo[T]", "T *int", "All", "func() ([]T, error)"},
		{"C[T e2e.Number]=Calc[T]", "C", "Calc[T]", "T e2e.Number", "Add", "func(a T, b T) T"},
	}
	for _, tt := range tests {
		t.Run(tt.spec, func(t *testing.T) {
			iface := load(t, tt.spec).Interfaces[0]
			if iface.Name != tt.name || iface.Source != tt.source {
				t.Errorf("name, source = %q, %q; want %q, %q", iface.Name, iface.Source, tt.name, tt.source)
			}
			if got := params(iface); got != tt.params {
				t.Errorf("type params = %q; want %q", got, tt.params)
			}
			if got := method(t, iface, tt.method); got != tt.sig {
				t.Errorf("%s = %q; want %q", tt.method, got, tt.sig)
			}
		})
	}
}

func TestAllInterfaces(t *testing.T) {
	pkg, err := loader.LoadPackage(loader.Config{Exclude: map[string]bool{"Plain": true}}, e2e, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, iface := range pkg.Interfaces {
		names = append(names, iface.Name)
	}
	// Number is a constraint and is skipped; Plain is excluded.
	want := "Repo,Summer,Stringish,IntRepo,UserRepo,PairRepo,Cache,Weird,Calc,Ptr,Tree,Node,File"
	if got := strings.Join(names, ","); got != want {
		t.Errorf("got %s; want %s", got, want)
	}
}

func TestErrors(t *testing.T) {
	tests := []struct{ spec, want string }{
		{"Nope", "does not exist"},
		{"Number", "constraint interface"},
		{"Repo", ""},
		{"Repo[]", "invalid spec"},
		{"Repo[nope.T]", "unknown package nope"},
		{"Repo[model.Nope]", "undefined: model.Nope"},
		{"Calc[string]", "does not satisfy"},
		{"Plain[int]", "not a generic type"},
		{"X=Repo", "used without instantiation"},
		{"X[V any]=Cache[V, int]", "does not satisfy comparable"},
		{"Repo[struct{ A int }]", "unsupported type expression"},
		{"Repo[[n]int]", "integer literal"},
		{"Repo[[99999999999999999999]int]", "invalid array length"},
		{"Repo[[2]nope]", "undefined: nope"},
		{"Repo[map[nope]int]", "undefined: nope"},
		{"Repo[map[int]nope]", "undefined: nope"},
		{"Repo[chan nope]", "undefined: nope"},
		{"Repo[*nope]", "undefined: nope"},
		{"Repo[func(nope)]", "undefined: nope"},
		{"Repo[func() nope]", "undefined: nope"},
		{"Repo[interface{ M(nope) }]", "undefined: nope"},
		{"Repo[interface{ nope }]", "undefined: nope"},
		{"Repo[func(...int, int)]", "invalid spec"},
		{"Nope[int]", "undefined: Nope"},
		{"X[T any, T any]=Repo[T]", "redeclared"},
		{"X[T int & string]=Repo[T]", "invalid spec"},
		{"X[T !int]=Repo[T]", "invalid spec"},
		{"X[T ~nope]=Repo[T]", "undefined: nope"},
		{"X[T nope | int]=Repo[T]", "undefined: nope"},
		{"X[T int | nope]=Repo[T]", "undefined: nope"},
		{"X=Number", "constraint interface"},
		{"X=Plain", ""},
		{"X=Repo[Repo]", "used without instantiation"},
	}
	for _, tt := range tests {
		t.Run(tt.spec, func(t *testing.T) {
			_, err := loader.LoadPackage(loader.Config{}, e2e, []string{tt.spec})
			switch {
			case tt.want == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Fatalf("error = %v; want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestImportsFlag(t *testing.T) {
	cfg := loader.Config{Imports: map[string]string{"m": e2e + "/model"}}
	pkg, err := loader.LoadPackage(cfg, e2e, []string{"Repo[m.User]"})
	if err != nil {
		t.Fatal(err)
	}
	if got := pkg.Interfaces[0].Name; got != "RepoModelUser" {
		t.Errorf("name = %s", got)
	}
}

func TestLoadFile(t *testing.T) {
	pkg, err := loader.LoadFile(loader.Config{}, "../internal/e2e/model/model.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(pkg.Interfaces) != 1 || pkg.Interfaces[0].Name != "Getter" {
		t.Fatalf("got %+v", pkg.Interfaces)
	}
}
