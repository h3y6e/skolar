package domain_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/testutil"
)

func vercelContent(t *testing.T, dir string) fs.FS {
	t.Helper()

	files, err := domain.VercelFiles(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}

	m := fstest.MapFS{}
	for _, f := range files {
		m[f.Path] = &fstest.MapFile{Data: f.Data, Mode: f.Mode}
	}

	return m
}

func writeSkillWithMetadata(t *testing.T, skillsDir, name string, meta domain.SourceMetadata) {
	t.Helper()

	content, err := domain.InjectSourceMetadata("# "+name+"\n", meta)
	if err != nil {
		t.Fatalf("InjectSourceMetadata() error = %v", err)
	}

	testutil.WriteFiles(t, skillsDir, map[string]string{name + "/SKILL.md": content})
}

func TestDiffStat(t *testing.T) {
	t.Parallel()

	t.Run("ロックファイルのスキルを更新するとき、vercel-labs/skills が含めないファイルは数えられない", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir := t.TempDir()
		testutil.WriteFiles(t, dir, map[string]string{
			"installed/SKILL.md":     "# A\n",
			"upstream/SKILL.md":      "# A v2\n",
			"upstream/metadata.json": "{}\n",
		})
		want := vercelContent(t, filepath.Join(dir, "upstream"))

		// Act
		got, err := domain.DiffStat(want, os.DirFS(filepath.Join(dir, "installed")))

		// Assert
		if err != nil || got != (domain.Stat{Added: 1, Deleted: 1, Files: 1}) {
			t.Errorf("DiffStat() = %+v, %v, want +1 -1 in 1 file", got, err)
		}
	})

	t.Run("更新が空ファイルの追加、インストール済みリンクの削除、モードのみの変更を含むとき、ファイルとリンクが数えられる", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir := t.TempDir()
		testutil.WriteFiles(t, dir, map[string]string{
			"installed/SKILL.md":   "# A\n",
			"installed/run.sh":     "echo\n",
			"upstream/SKILL.md":    "# A\n",
			"upstream/run.sh":      "echo\n",
			"upstream/__init__.py": "",
		})

		if err := os.Chmod(filepath.Join(dir, "upstream", "run.sh"), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.Symlink("SKILL.md", filepath.Join(dir, "installed", "link.md")); err != nil {
			t.Fatal(err)
		}

		want := vercelContent(t, filepath.Join(dir, "upstream"))

		// Act
		got, err := domain.DiffStat(want, os.DirFS(filepath.Join(dir, "installed")))

		// Assert
		if err != nil || got != (domain.Stat{Files: 2}) {
			t.Errorf("DiffStat() = %+v, %v, want +0 -0 in 2 files", got, err)
		}
	})

	t.Run("gh skill を更新するとき、書き換えられたソースのメタデータは数えられない", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir := t.TempDir()
		meta := domain.SourceMetadata{RepoURL: "https://github.com/o/r", Ref: "refs/tags/v1.0.0", TreeSHA: "old", Path: "skills/a"}
		writeSkillWithMetadata(t, filepath.Join(dir, "installed"), "a", meta)
		testutil.WriteFiles(t, dir, map[string]string{"upstream/SKILL.md": "# a\n", "upstream/references/notes.md": "notes\n"})
		installed := os.DirFS(filepath.Join(dir, "installed", "a"))

		want, err := domain.TreeSHA("new").Normalize(installed, os.DirFS(filepath.Join(dir, "upstream")))
		if err != nil {
			t.Fatal(err)
		}

		// Act
		got, err := domain.DiffStat(want, installed)

		// Assert
		if err != nil || got != (domain.Stat{Added: 1, Files: 1}) {
			t.Errorf("DiffStat() = %+v, %v, want +1 -0 in 1 file", got, err)
		}
	})

	t.Run("行の移動、ファイル末尾の変更、重複する行があるとき、行数は git diff --numstat と同じになる", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir := t.TempDir()
		testutil.WriteFiles(t, dir, map[string]string{
			"installed/SKILL.md": "a\nb\nc\nd\n",
			"installed/tail.md":  "x\ny",
			"upstream/SKILL.md":  "b\nc\nd\na\nb\n",
			"upstream/tail.md":   "x\ny\n",
		})
		want := vercelContent(t, filepath.Join(dir, "upstream"))

		// Act
		got, err := domain.DiffStat(want, os.DirFS(filepath.Join(dir, "installed")))

		// Assert
		if err != nil || got != (domain.Stat{Added: 3, Deleted: 2, Files: 2}) {
			t.Errorf("DiffStat() = %+v, %v, want +3 -2 in 2 files", got, err)
		}
	})

	t.Run("インストール済みリンクが同じパスの上流ファイルに置き換わるとき、そのパスは 1 度だけ数えられる", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir := t.TempDir()
		testutil.WriteFiles(t, dir, map[string]string{
			"installed/SKILL.md": "# A\n",
			"upstream/SKILL.md":  "# A\n",
			"upstream/link.md":   "# A\n",
		})

		if err := os.Symlink("SKILL.md", filepath.Join(dir, "installed", "link.md")); err != nil {
			t.Fatal(err)
		}

		want := vercelContent(t, filepath.Join(dir, "upstream"))

		// Act
		got, err := domain.DiffStat(want, os.DirFS(filepath.Join(dir, "installed")))

		// Assert
		if err != nil || got.Files != 1 {
			t.Errorf("DiffStat() = %+v, %v, want 1 file", got, err)
		}
	})
}
