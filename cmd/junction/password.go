package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/jinglu99/junction/internal/config"
	"github.com/jinglu99/junction/internal/httpapi"
	"github.com/jinglu99/junction/internal/store"
)

// readPassword 在终端上不回显地输入两次；非终端（安装脚本经管道传入）时读第一行。
func readPassword(in *os.File, stderr io.Writer) (string, error) {
	if !term.IsTerminal(int(in.Fd())) {
		line, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && line == "" {
			return "", fmt.Errorf("没有读到密码：%w", err)
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	fmt.Fprint(stderr, "新的管理密码：")
	a, err := term.ReadPassword(int(in.Fd()))
	fmt.Fprintln(stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(stderr, "再输入一次：")
	b, err := term.ReadPassword(int(in.Fd()))
	fmt.Fprintln(stderr)
	if err != nil {
		return "", err
	}
	if string(a) != string(b) {
		return "", fmt.Errorf("两次输入不一致")
	}
	return string(a), nil
}

func runPassword(ctx context.Context, getenv func(string) string, in *os.File, stdout, stderr io.Writer) int {
	cfg, err := config.Load(getenv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	pw, err := readPassword(in, stderr)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	st, err := store.Open(ctx, dbPath(cfg))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer st.Close()
	if err := httpapi.SetPassword(ctx, st, pw); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintln(stdout, "管理密码已设置；已登录的页面在管理服务重启后需要重新登录")
	return 0
}
