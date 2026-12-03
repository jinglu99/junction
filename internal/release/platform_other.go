//go:build !arm || (!goarm.7 && !arm.7)

package release

func goarm() int { return 0 }
