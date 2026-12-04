package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{name: "version", args: []string{"version"}, wantCode: 0, wantStdout: "junction dev "},
		{name: "help", args: []string{"help"}, wantCode: 0, wantStdout: "用法：junction"},
		{name: "无参数", args: nil, wantCode: 2, wantStderr: "用法：junction"},
		{name: "未知命令", args: []string{"serve-x"}, wantCode: 2, wantStderr: "未知命令：serve-x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tt.args, &stdout, &stderr)
			if code != tt.wantCode {
				t.Errorf("退出码 = %d，期望 %d", code, tt.wantCode)
			}
			if !strings.HasPrefix(stdout.String(), tt.wantStdout) {
				t.Errorf("stdout = %q，期望以 %q 开头", stdout.String(), tt.wantStdout)
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q，期望包含 %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}
