// Copyright 2026 Zauberhaus
// Licensed to Zauberhaus under one or more agreements.
// Zauberhaus licenses this file to you under the Apache 2.0 License.
// See the LICENSE file in the project root for more information.

// Package e2e declares interfaces covering every generic construct the
// generator supports. Its mocks live in ./mocks and are exercised by tests.
package e2e

import (
	"context"
	"io"

	"github.com/zauberhaus/mockgen/internal/e2e/model"
)

//go:generate go run github.com/zauberhaus/mockgen -write_command_comment=false -destination mocks/mocks.go -package mocks . "Plain,Repo,Summer,Stringish,IntRepo,UserRepo,PairRepo,Cache,Weird,Calc,Ptr,Repo[model.User],StringCache[V any]=Cache[string, V],PairCache=Cache[string, *model.Pair[string, []byte]],Tree,Node,File"
//go:generate go run github.com/zauberhaus/mockgen -write_command_comment=false -typed -destination mocks/typed.go -package mocks -mock_names Repo=TypedRepo,Ptr=TypedPtr . Repo,Ptr

// Number is a named constraint.
type Number interface{ ~int | ~int64 | ~float64 }

// Plain is not generic; its mock must match upstream mockgen exactly.
type Plain interface {
	Do(ctx context.Context, names ...string) (int, error)
}

// Repo is a plain generic interface.
type Repo[T any] interface {
	Save(ctx context.Context, items ...T) error
	All() ([]T, error)
}

// Summer has an inline union constraint.
type Summer[T ~int | ~float64] interface {
	Sum(...T) T
}

// Stringish has an inline constraint with a type term and a method.
type Stringish[T interface {
	~string
	Len() int
}] interface {
	Do(T)
}

// IntRepo is an alias of an instantiation: its mock is not generic.
type IntRepo = Repo[int]

// UserRepo is a defined type from an instantiation.
type UserRepo Repo[string]

// PairRepo is a generic alias.
type PairRepo[K comparable] = Repo[model.Pair[K, int]]

// Cache embeds an instantiated interface from another package.
type Cache[K comparable, V any] interface {
	model.Getter[V]
	Put(K, V)
}

// Weird has a struct literal that mentions a type parameter.
type Weird[T any] interface {
	Meta() struct{ N T }
}

// Calc uses a named constraint.
type Calc[T Number] interface {
	Add(a, b T) T
}

// Ptr uses the pointer-method constraint pattern.
type Ptr[T any, PT interface {
	*T
	Reset()
}] interface {
	New() PT
}

// Tree is a recursive generic interface.
type Tree[T any] interface {
	Value() T
	Children() []Tree[T]
}

// Node returns itself.
type Node interface {
	Clone() Node
}

// File embeds a standard library interface and has named results.
type File interface {
	io.Closer
	Stat() (size int64, err error)
}
