// Copyright 2026 Zauberhaus
// Licensed to Zauberhaus under one or more agreements.
// Zauberhaus licenses this file to you under the Apache 2.0 License.
// See the LICENSE file in the project root for more information.

// Package model holds types that the e2e interfaces and specs refer to.
package model

// User is a sample entity.
type User struct{ ID int }

// Pair is a generic struct from another package.
type Pair[K comparable, V any] struct {
	Key K
	Val V
}

// Getter is a generic interface from another package, for embedding.
type Getter[T any] interface {
	Get(key string) (T, error)
}
