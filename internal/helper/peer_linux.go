package helper

import (
	"net"

	"golang.org/x/sys/unix"
)

// PeerUID 读取 unix socket 对端进程的 uid（SO_PEERCRED）。helper 只在 macOS 上部署，Linux 实现供测试与交叉编译。
func PeerUID(c *net.UnixConn) (int, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return -1, err
	}
	uid := -1
	var gerr error
	err = raw.Control(func(fd uintptr) {
		var cred *unix.Ucred
		cred, gerr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if gerr == nil {
			uid = int(cred.Uid)
		}
	})
	if err != nil {
		return -1, err
	}
	return uid, gerr
}
