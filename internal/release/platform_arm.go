//go:build arm

package release

import "runtime"

func goarm() int { return runtime.GOARM }
