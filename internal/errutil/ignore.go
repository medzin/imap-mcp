// Package errutil provides helpers for handling errors.
package errutil

// Ignore runs a cleanup function and discards its error.
func Ignore(cleanup func() error) {
	_ = cleanup()
}
