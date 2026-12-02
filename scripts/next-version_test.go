package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitEnv 屏蔽本机的 git 配置，测试只依赖 git 自身的行为
var gitEnv = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	args = append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), gitEnv...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// runScript 在 dir 里执行 scripts/ 下的脚本，返回合并后的输出
func runScript(t *testing.T, dir, name string, env, args []string) (string, error) {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(wd, name), args...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), gitEnv...), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func newRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "init")
	return dir
}

func commit(t *testing.T, dir string) {
	t.Helper()
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "x")
}

func tag(t *testing.T, dir, name string) {
	t.Helper()
	git(t, dir, "tag", name)
}

func TestNextVersion(t *testing.T) {
	onPreRelease := func(t *testing.T, dir string) {
		git(t, dir, "switch", "-q", "-c", "pre-release")
	}
	cases := []struct {
		name    string
		channel string
		want    string // 期望的完整输出
		wantErr string // 期望报错里包含的文字
		setup   func(t *testing.T, dir string)
	}{
		{
			name: "main 还没有正式版，从 v0.1.0 起",
			want: "v0.1.0\n",
		},
		{
			name: "main 取最新的正式版小版本加一，忽略 rc 标签",
			setup: func(t *testing.T, dir string) {
				commit(t, dir)
				tag(t, dir, "v0.1.0")
				commit(t, dir)
				tag(t, dir, "v0.1.0-rc.9")
				commit(t, dir)
				tag(t, dir, "v0.2.0")
				commit(t, dir)
			},
			want: "v0.3.0\n",
		},
		{
			name: "main 当前提交已有正式版标签则沿用",
			setup: func(t *testing.T, dir string) {
				commit(t, dir)
				tag(t, dir, "v0.1.0")
				commit(t, dir)
				tag(t, dir, "v0.2.0")
			},
			want: "v0.2.0\n",
		},
		{
			name: "main 标签按版本序比较",
			setup: func(t *testing.T, dir string) {
				commit(t, dir)
				tag(t, dir, "v0.9.0")
				commit(t, dir)
				tag(t, dir, "v0.10.0")
				commit(t, dir)
			},
			want: "v0.11.0\n",
		},
		{
			name: "main 快进到带 rc 标签的提交",
			setup: func(t *testing.T, dir string) {
				onPreRelease(t, dir)
				commit(t, dir)
				tag(t, dir, "v0.1.0-rc.5")
				git(t, dir, "switch", "-q", "main")
				git(t, dir, "merge", "-q", "--ff-only", "pre-release")
			},
			want: "v0.1.0\n",
		},
		{
			name:    "pre-release 还没有正式版",
			channel: "pre-release",
			want:    "v0.1.0-rc.1\n",
		},
		{
			name:    "pre-release 序号按数值加一",
			channel: "pre-release",
			setup: func(t *testing.T, dir string) {
				commit(t, dir)
				tag(t, dir, "v0.1.0-rc.1")
				commit(t, dir)
				tag(t, dir, "v0.1.0-rc.10")
				commit(t, dir)
			},
			want: "v0.1.0-rc.11\n",
		},
		{
			name:    "pre-release 正式版发布后从下一个版本号的 rc.1 开始",
			channel: "pre-release",
			setup: func(t *testing.T, dir string) {
				commit(t, dir)
				tag(t, dir, "v0.1.0-rc.1")
				commit(t, dir)
				tag(t, dir, "v0.1.0")
				commit(t, dir)
			},
			want: "v0.2.0-rc.1\n",
		},
		{
			name:    "pre-release 当前提交已有 rc 标签则沿用",
			channel: "pre-release",
			setup: func(t *testing.T, dir string) {
				commit(t, dir)
				tag(t, dir, "v0.1.0-rc.1")
				commit(t, dir)
				tag(t, dir, "v0.1.0-rc.2")
			},
			want: "v0.1.0-rc.2\n",
		},
		{
			name:    "pre-release 当前提交已是正式版则不输出",
			channel: "pre-release",
			setup:   func(t *testing.T, dir string) { commit(t, dir); tag(t, dir, "v0.1.0") },
			want:    "",
		},
		{
			name:    "pre-release 重跑旧的运行不产生新版本号",
			channel: "pre-release",
			setup: func(t *testing.T, dir string) {
				commit(t, dir)
				tag(t, dir, "v0.1.0-rc.3")
				commit(t, dir)
				tag(t, dir, "v0.2.0")
				git(t, dir, "checkout", "-q", "--detach", "v0.1.0-rc.3")
			},
			want: "v0.1.0-rc.3\n",
		},
		{
			name:    "未知分支",
			channel: "release",
			wantErr: "main 或 pre-release",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := newRepo(t)
			if c.setup != nil {
				c.setup(t, dir)
			}
			channel := c.channel
			if channel == "" {
				channel = "main"
			}
			out, err := runScript(t, dir, "next-version.sh", nil, []string{channel})
			if c.wantErr != "" {
				if err == nil || !strings.Contains(out, c.wantErr) {
					t.Fatalf("期望报错含 %q，得到：%v\n%s", c.wantErr, err, out)
				}
				return
			}
			if err != nil || out != c.want {
				t.Fatalf("期望 %q，得到 %q：%v", c.want, out, err)
			}
		})
	}
}

func TestNextVersionRejectsShallowClone(t *testing.T) {
	dir := newRepo(t)
	tag(t, dir, "v0.1.0")
	shallow := filepath.Join(t.TempDir(), "shallow")
	git(t, t.TempDir(), "clone", "-q", "--depth", "1", "file://"+dir, shallow)
	out, err := runScript(t, shallow, "next-version.sh", nil, []string{"main"})
	if err == nil || !strings.Contains(out, "浅克隆") {
		t.Fatalf("浅克隆应报错，得到：%v\n%s", err, out)
	}
}
