// Copyright 2026 Zauberhaus
// Licensed to Zauberhaus under one or more agreements.
// Zauberhaus licenses this file to you under the Apache 2.0 License.
// See the LICENSE file in the project root for more information.

package mocks_test

import (
	"context"
	"errors"
	"io"
	"testing"

	"go.uber.org/mock/gomock"

	"github.com/zauberhaus/mockgen/internal/e2e"
	"github.com/zauberhaus/mockgen/internal/e2e/mocks"
	"github.com/zauberhaus/mockgen/internal/e2e/model"
)

type str string

func (s str) Len() int { return len(s) }

type thing struct{ n int }

func (t *thing) Reset() { t.n = 0 }

// Every mock implements the interface it was generated from.
var (
	_ e2e.Plain                                      = (*mocks.MockPlain)(nil)
	_ e2e.Repo[string]                               = (*mocks.MockRepo[string])(nil)
	_ e2e.Summer[float64]                            = (*mocks.MockSummer[float64])(nil)
	_ e2e.Stringish[str]                             = (*mocks.MockStringish[str])(nil)
	_ e2e.IntRepo                                    = (*mocks.MockIntRepo)(nil)
	_ e2e.UserRepo                                   = (*mocks.MockUserRepo)(nil)
	_ e2e.PairRepo[string]                           = (*mocks.MockPairRepo[string])(nil)
	_ e2e.Cache[string, int]                         = (*mocks.MockCache[string, int])(nil)
	_ e2e.Weird[int]                                 = (*mocks.MockWeird[int])(nil)
	_ e2e.Calc[int64]                                = (*mocks.MockCalc[int64])(nil)
	_ e2e.Ptr[thing, *thing]                         = (*mocks.MockPtr[thing, *thing])(nil)
	_ e2e.Repo[model.User]                           = (*mocks.MockRepoModelUser)(nil)
	_ e2e.Cache[string, bool]                        = (*mocks.MockStringCache[bool])(nil)
	_ e2e.Cache[string, *model.Pair[string, []byte]] = (*mocks.MockPairCache)(nil)
	_ e2e.Repo[int]                                  = (*mocks.TypedRepo[int])(nil)
	_ e2e.Tree[string]                               = (*mocks.MockTree[string])(nil)
	_ e2e.Node                                       = (*mocks.MockNode)(nil)
	_ e2e.File                                       = (*mocks.MockFile)(nil)
	_ e2e.Ptr[thing, *thing]                         = (*mocks.TypedPtr[thing, *thing])(nil)
)

func TestPlain(t *testing.T) {
	m := mocks.NewMockPlain(gomock.NewController(t))
	m.EXPECT().Do(gomock.Any(), "a", "b").Return(2, nil)
	if n, err := m.Do(context.Background(), "a", "b"); n != 2 || err != nil {
		t.Fatalf("got %d, %v", n, err)
	}
}

func TestGenericVariadic(t *testing.T) {
	m := mocks.NewMockRepo[model.User](gomock.NewController(t))
	want := errors.New("boom")
	m.EXPECT().Save(gomock.Any(), model.User{ID: 1}, model.User{ID: 2}).Return(want)
	m.EXPECT().All().Return([]model.User{{ID: 7}}, nil)
	if err := m.Save(context.Background(), model.User{ID: 1}, model.User{ID: 2}); err != want {
		t.Fatalf("Save: %v", err)
	}
	if all, _ := m.All(); len(all) != 1 || all[0].ID != 7 {
		t.Fatalf("All: %v", all)
	}
}

func TestUnionConstraint(t *testing.T) {
	m := mocks.NewMockSummer[int](gomock.NewController(t))
	m.EXPECT().Sum(1, 2, 3).Return(6)
	if got := m.Sum(1, 2, 3); got != 6 {
		t.Fatalf("got %d", got)
	}
}

func TestNilResultIsZero(t *testing.T) {
	m := mocks.NewMockSummer[float64](gomock.NewController(t))
	m.EXPECT().Sum() // no Return: zero values
	if got := m.Sum(); got != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestInstantiatedAliasIsNotGeneric(t *testing.T) {
	var r e2e.IntRepo = mocks.NewMockIntRepo(gomock.NewController(t)) // no type argument needed
	m := r.(*mocks.MockIntRepo)
	m.EXPECT().All().Return([]int{1, 2}, nil)
	if got, _ := r.All(); len(got) != 2 {
		t.Fatalf("got %v", got)
	}
}

func TestGenericAlias(t *testing.T) {
	m := mocks.NewMockPairRepo[string](gomock.NewController(t))
	p := model.Pair[string, int]{Key: "k", Val: 1}
	m.EXPECT().Save(gomock.Any(), p).Return(nil)
	if err := m.Save(context.Background(), p); err != nil {
		t.Fatal(err)
	}
}

func TestEmbeddedInstantiation(t *testing.T) {
	m := mocks.NewMockCache[string, int](gomock.NewController(t))
	m.EXPECT().Put("a", 1)
	m.EXPECT().Get("a").Return(1, nil)
	m.Put("a", 1)
	if v, err := m.Get("a"); v != 1 || err != nil {
		t.Fatalf("got %d, %v", v, err)
	}
}

func TestStructLiteral(t *testing.T) {
	m := mocks.NewMockWeird[string](gomock.NewController(t))
	m.EXPECT().Meta().Return(struct{ N string }{N: "x"})
	if got := m.Meta(); got.N != "x" {
		t.Fatalf("got %v", got)
	}
}

func TestPointerMethodConstraint(t *testing.T) {
	m := mocks.NewMockPtr[thing, *thing](gomock.NewController(t))
	m.EXPECT().New().Return(&thing{n: 3})
	if got := m.New(); got.n != 3 {
		t.Fatalf("got %v", got)
	}
}

func TestPartialInstantiation(t *testing.T) {
	m := mocks.NewMockStringCache[[]byte](gomock.NewController(t))
	m.EXPECT().Put("k", []byte("v"))
	m.Put("k", []byte("v"))
}

func TestTyped(t *testing.T) {
	m := mocks.NewTypedRepo[int](gomock.NewController(t))
	m.EXPECT().All().DoAndReturn(func() ([]int, error) { return []int{4}, nil })
	m.EXPECT().Save(gomock.Any(), 1).Return(nil)
	if got, _ := m.All(); got[0] != 4 {
		t.Fatalf("got %v", got)
	}
	if err := m.Save(context.Background(), 1); err != nil {
		t.Fatal(err)
	}

	p := mocks.NewTypedPtr[thing, *thing](gomock.NewController(t))
	p.EXPECT().New().Return(&thing{n: 9})
	if p.New().n != 9 {
		t.Fatal("typed Return")
	}
}

func TestRecursiveGeneric(t *testing.T) {
	ctrl := gomock.NewController(t)
	root, leaf := mocks.NewMockTree[int](ctrl), mocks.NewMockTree[int](ctrl)
	root.EXPECT().Children().Return([]e2e.Tree[int]{leaf})
	leaf.EXPECT().Value().Return(42)
	if got := root.Children()[0].Value(); got != 42 {
		t.Fatalf("got %d", got)
	}
}

func TestSelfReference(t *testing.T) {
	ctrl := gomock.NewController(t)
	a, b := mocks.NewMockNode(ctrl), mocks.NewMockNode(ctrl)
	a.EXPECT().Clone().Return(b)
	if a.Clone() != e2e.Node(b) {
		t.Fatal("Clone returned the wrong node")
	}
}

func TestEmbeddedAndNamedResults(t *testing.T) {
	m := mocks.NewMockFile(gomock.NewController(t))
	m.EXPECT().Stat().Return(int64(7), nil)
	m.EXPECT().Close().Return(io.ErrClosedPipe)
	if size, err := m.Stat(); size != 7 || err != nil {
		t.Fatalf("got %d, %v", size, err)
	}
	if err := m.Close(); err != io.ErrClosedPipe {
		t.Fatalf("got %v", err)
	}
}
