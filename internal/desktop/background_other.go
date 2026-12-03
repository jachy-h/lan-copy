//go:build !darwin

package desktop

import "errors"

// ShouldStartBackground reports whether a bare launch should move itself to
// the background. Only macOS provides that behavior.
func ShouldStartBackground() bool { return false }

// StartBackground is only implemented on macOS.
func StartBackground() error { return errors.New("background launch is only supported on macOS") }
