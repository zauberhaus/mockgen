// Copyright 2026 Zauberhaus
// Licensed to Zauberhaus under one or more agreements.
// Zauberhaus licenses this file to you under the Apache 2.0 License.
// See the LICENSE file in the project root for more information.

package generator

import (
	"go/types"
	"testing"
)

func TestSanitize(t *testing.T) {
	for in, want := range map[string]string{
		"foo":     "foo",
		"foo-bar": "foo_bar",
		"1x":      "_x",
		"_":       "x",
		"a.b2":    "a_b2",
	} {
		if got := sanitize(in); got != want {
			t.Errorf("sanitize(%q) = %q; want %q", in, got, want)
		}
	}
}

func TestIsStd(t *testing.T) {
	for path, want := range map[string]bool{
		"io":                      true,
		"net/http":                true,
		"go.uber.org/mock/gomock": false,
		"example.com/mod":         false,
	} {
		if got := isStd(path); got != want {
			t.Errorf("isStd(%q) = %v", path, got)
		}
	}
}

func TestAllocate(t *testing.T) {
	a := newIdentifierAllocator([]string{"m", "m_2"})
	if got := a.allocate("m"); got != "m_3" {
		t.Errorf("got %s", got)
	}
	if got := a.allocate("x"); got != "x" {
		t.Errorf("got %s", got)
	}
}

// walkPackages must find packages wherever a type can mention them.
func TestWalkPackages(t *testing.T) {
	p := types.NewPackage("example.com/p", "p")
	named := types.NewNamed(types.NewTypeName(0, p, "T", nil), types.Typ[types.Int], nil)
	q := types.NewPackage("example.com/q", "q")
	alias := types.NewAlias(types.NewTypeName(0, q, "A", nil), types.Typ[types.Int])
	r := types.NewPackage("example.com/r", "r")
	rNamed := types.NewNamed(types.NewTypeName(0, r, "R", nil), types.Typ[types.Int], nil)

	field := types.NewField(0, nil, "F", types.NewMap(named, types.NewChan(types.SendRecv, alias)), false)
	method := types.NewFunc(0, nil, "M", types.NewSignatureType(nil, nil, nil,
		types.NewTuple(types.NewParam(0, nil, "", types.NewArray(rNamed, 2))), nil, false))
	union := types.NewUnion([]*types.Term{types.NewTerm(true, types.Typ[types.Int]), types.NewTerm(false, named)})
	iface := types.NewInterfaceType([]*types.Func{method}, []types.Type{union})
	t0 := types.NewTuple(
		types.NewParam(0, nil, "", types.NewPointer(types.NewStruct([]*types.Var{field}, nil))),
		types.NewParam(0, nil, "", types.NewSlice(iface)),
	)

	got := map[string]bool{}
	walkPackages(t0, func(p *types.Package) { got[p.Path()] = true })
	for _, want := range []string{"example.com/p", "example.com/q", "example.com/r"} {
		if !got[want] {
			t.Errorf("missing %s in %v", want, got)
		}
	}
}
