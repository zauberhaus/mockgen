// Package mod is a fixture for loader and generator tests.
package mod

import (
	html_template "html/template"
	"io"
	"text/template"
)

// Empty has no methods, so its mock needs no reflect import.
type Empty interface{}

// Templates uses two packages that are both named template.
type Templates interface {
	Text(*template.Template) io.Reader
	HTML() (*html_template.Template, error)
}

// PtrOnly has a single pointer constraint.
type PtrOnly[T interface{ *int }] interface {
	Get() T
}

// Self refers to a type of its own package.
type Self interface {
	Me() S
}

// S is not an interface.
type S struct{}

// F is not a type.
func F() {}

// Expecter has a method that clashes with the mock's EXPECT.
type Expecter interface {
	EXPECT() int
}

// Mixed has named results, an embedded interface from the standard library
// and an unexported method.
type Mixed interface {
	io.Closer
	Stat() (size int64, err error)
	secret() string
}
