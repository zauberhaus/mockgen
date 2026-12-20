package mod

// Tested is only visible to tests.
type Tested interface {
	Check() bool
}
