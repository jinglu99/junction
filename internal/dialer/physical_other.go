//go:build !darwin

package dialer

// Physical 在 macOS 以外与 Direct 相同：Linux 上靠 TUN 的 exclude-uid 绕开。
func Physical() DirectDialer { return Direct() }
