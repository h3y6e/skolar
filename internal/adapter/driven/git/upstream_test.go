package git_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/h3y6e/skolar/internal/adapter/driven/git"
	"github.com/h3y6e/skolar/internal/testutil"
)

func TestUpstreamTreeGH(t *testing.T) {
	t.Parallel()

	t.Run("スキルが実行ファイルとリンクを含むとき、gh skill 形式の内容は gh skill と同様に両方を 0644 にしてリンクはリンク先を内容とするファイルにする", func(t *testing.T) {
		t.Parallel()
		// Arrange
		repo := testutil.InitWorkRepo(t)
		testutil.Commit(t, repo, "init", map[string]string{"skills/s/SKILL.md": "# S\n", "skills/s/run.sh": "echo\n"})

		if err := os.Chmod(filepath.Join(repo, "skills", "s", "run.sh"), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.Symlink("SKILL.md", filepath.Join(repo, "skills", "s", "link.md")); err != nil {
			t.Fatal(err)
		}

		testutil.Commit(t, repo, "add", nil)
		tree := strings.TrimSpace(testutil.Git(t, repo, "rev-parse", "HEAD:skills/s"))

		// Act
		trees, errs := git.NewUpstream(newCache(t), git.GH).Tree(t.Context(), repo, tree)

		// Assert
		if errs[tree] != nil {
			t.Fatalf("Tree() error = %v", errs[tree])
		}

		for name, want := range map[string]string{"run.sh": "echo\n", "link.md": "SKILL.md"} {
			info, err := fs.Stat(trees[tree], name)
			if err != nil || info.Mode() != 0o644 {
				t.Errorf("%s mode = %v, %v, want -rw-r--r--", name, info, err)
				continue
			}

			if data, _ := fs.ReadFile(trees[tree], name); string(data) != want {
				t.Errorf("%s = %q, want %q", name, data, want)
			}
		}
	})
}
