package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunHelperArgs(t *testing.T) {
	cases := []struct {
		name string
		args []string
		euid int
		code int
		msg  string
	}{
		{"缺少子命令", nil, 0, 2, "用法"},
		{"不是 root", []string{"run"}, 501, 1, "root"},
		{"未知子命令", []string{"exec"}, 0, 2, "用法"},
		{"install 参数错误", []string{"install", "--bad"}, 0, 2, ""},
		{"install 参数无效", []string{"install", "--uid", "0"}, 0, 1, "uid"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			code := runHelper(c.args, func() int { return c.euid }, &out, &errb)
			if code != c.code || !strings.Contains(errb.String(), c.msg) {
				t.Fatalf("code=%d stderr=%q", code, errb.String())
			}
		})
	}
}
