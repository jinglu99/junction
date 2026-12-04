package scripts

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// mergeIdentity 是执行合并的提交者，相当于 CI 里传给脚本的身份
var mergeIdentity = []string{
	"GIT_AUTHOR_NAME=github-actions[bot]", "GIT_AUTHOR_EMAIL=actions@github.com",
	"GIT_COMMITTER_NAME=github-actions[bot]", "GIT_COMMITTER_EMAIL=actions@github.com",
}

// newRemote 用 bare 仓库模拟远程：setup 在一个普通克隆里准备分支并推送，
// 返回这个“远程”和一个停在 main 最新提交上的干净检出（相当于 CI 里的 checkout）
func newRemote(t *testing.T, setup func(t *testing.T, w string)) (bare, ci string) {
	t.Helper()
	bare = filepath.Join(t.TempDir(), "remote.git")
	git(t, t.TempDir(), "init", "-q", "--bare", "-b", "main", bare)
	w := filepath.Join(t.TempDir(), "work")
	git(t, t.TempDir(), "clone", "-q", "file://"+bare, w)
	git(t, w, "commit", "-q", "--allow-empty", "-m", "init")
	git(t, w, "push", "-q", "origin", "main")
	if setup != nil {
		setup(t, w)
	}
	ci = filepath.Join(t.TempDir(), "ci")
	git(t, t.TempDir(), "clone", "-q", "file://"+bare, ci)
	git(t, ci, "checkout", "-q", "--detach", "origin/main")
	return bare, ci
}

func commitFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", name)
	git(t, dir, "commit", "-q", "-m", "add "+name)
}

func ref(t *testing.T, bare, name string) string {
	t.Helper()
	return strings.TrimSpace(git(t, bare, "rev-parse", name))
}

func files(t *testing.T, bare, commit string) []string {
	t.Helper()
	return strings.Fields(git(t, bare, "ls-tree", "-r", "--name-only", commit))
}

func TestSyncPreRelease(t *testing.T) {
	sameAsMain := func(t *testing.T, bare string) {
		t.Helper()
		if got := ref(t, bare, "refs/heads/pre-release"); got != ref(t, bare, "refs/heads/main") {
			t.Errorf("pre-release 应与 main 是同一个提交，得到 %s", got)
		}
	}
	cases := []struct {
		name    string
		setup   func(t *testing.T, w string)
		wantErr bool
		verify  func(t *testing.T, bare string)
	}{
		{
			name: "pre-release 落后于 main 时快进",
			setup: func(t *testing.T, w string) {
				git(t, w, "switch", "-q", "-c", "pre-release")
				git(t, w, "push", "-q", "-u", "origin", "pre-release")
				git(t, w, "switch", "-q", "main")
				commitFile(t, w, "main.txt", "main")
				git(t, w, "push", "-q", "origin", "main")
			},
			verify: sameAsMain,
		},
		{
			name: "pre-release 上已有新提交时把 main 合并回去",
			setup: func(t *testing.T, w string) {
				git(t, w, "switch", "-q", "-c", "pre-release")
				commitFile(t, w, "pre.txt", "pre")
				git(t, w, "push", "-q", "-u", "origin", "pre-release")
				git(t, w, "switch", "-q", "main")
				commitFile(t, w, "main.txt", "main")
				git(t, w, "push", "-q", "origin", "main")
			},
			verify: func(t *testing.T, bare string) {
				tip := ref(t, bare, "refs/heads/pre-release")
				parents := strings.Fields(git(t, bare, "rev-list", "--parents", "-n", "1", tip))
				if len(parents) != 3 || parents[2] != ref(t, bare, "refs/heads/main") {
					t.Errorf("应以 main 为第二父提交的合并提交结尾，得到 %q", parents)
				}
				if got, want := files(t, bare, tip), []string{"main.txt", "pre.txt"}; !slices.Equal(got, want) {
					t.Errorf("合并后的文件为 %v，期望 %v", got, want)
				}
			},
		},
		{
			name:   "远程没有 pre-release 时从 main 新建",
			verify: sameAsMain,
		},
		{
			name: "pre-release 已是最新时不做改动",
			setup: func(t *testing.T, w string) {
				git(t, w, "switch", "-q", "-c", "pre-release")
				git(t, w, "push", "-q", "-u", "origin", "pre-release")
			},
			verify: sameAsMain,
		},
		{
			name: "合并冲突时不改动远程",
			setup: func(t *testing.T, w string) {
				git(t, w, "switch", "-q", "-c", "pre-release")
				commitFile(t, w, "same.txt", "pre")
				git(t, w, "push", "-q", "-u", "origin", "pre-release")
				git(t, w, "switch", "-q", "main")
				commitFile(t, w, "same.txt", "main")
				git(t, w, "push", "-q", "origin", "main")
			},
			wantErr: true,
			verify: func(t *testing.T, bare string) {
				if got := git(t, bare, "show", "refs/heads/pre-release:same.txt"); got != "pre" {
					t.Errorf("pre-release 不应被改动，same.txt 为 %q", got)
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bare, ci := newRemote(t, c.setup)
			out, err := runScript(t, ci, "sync-pre-release.sh", mergeIdentity, []string{"origin/main"})
			if (err != nil) != c.wantErr {
				t.Fatalf("出错期望 %v，得到 %v\n%s", c.wantErr, err, out)
			}
			c.verify(t, bare)
		})
	}
}
