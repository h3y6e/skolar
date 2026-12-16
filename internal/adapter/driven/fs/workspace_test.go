package fs_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	skillfs "github.com/h3y6e/skolar/internal/adapter/driven/fs"
	"github.com/h3y6e/skolar/internal/testutil"
)

func replace(t *testing.T, skillsDir string, srcs map[string]fs.FS) {
	t.Helper()

	commit, _, err := skillfs.NewWorkspace(skillsDir).Replace(srcs)
	if err != nil {
		t.Fatalf("Replace() error = %v", err)
	}

	if err := commit(); err != nil {
		t.Fatalf("commit() error = %v", err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func TestWorkspaceReplace(t *testing.T) {
	t.Parallel()

	t.Run("スキルを置いたとき、ファイルがモードを保ってインストール先にコピーされる", func(t *testing.T) {
		t.Parallel()
		// Arrange
		srcDir := t.TempDir()
		skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")
		testutil.WriteFiles(t, srcDir, map[string]string{"SKILL.md": "# My Skill\n", "run.sh": "echo\n"})

		if err := os.Chmod(filepath.Join(srcDir, "run.sh"), 0o755); err != nil {
			t.Fatal(err)
		}

		// Act
		replace(t, skillsDir, map[string]fs.FS{"my-skill": os.DirFS(srcDir)})

		// Assert
		if got := readFile(t, filepath.Join(skillsDir, "my-skill", "SKILL.md")); got != "# My Skill\n" {
			t.Errorf("SKILL.md = %q, want %q", got, "# My Skill\n")
		}

		if info, err := os.Stat(filepath.Join(skillsDir, "my-skill", "run.sh")); err != nil || info.Mode().Perm() != 0o755 {
			t.Errorf("run.sh mode = %v, %v, want 0755", info, err)
		}
	})

	t.Run("スキルのディレクトリがすでにあるとき、置いた内容で置き換えられて古いファイルは残らない", func(t *testing.T) {
		t.Parallel()
		// Arrange
		skillsDir := t.TempDir()
		srcDir := t.TempDir()
		testutil.WriteFiles(t, skillsDir, map[string]string{"my-skill/SKILL.md": "# Old\n", "my-skill/old-file": "old content\n"})
		testutil.WriteFiles(t, srcDir, map[string]string{"SKILL.md": "# New\n", "new-file": "new content\n"})

		// Act
		replace(t, skillsDir, map[string]fs.FS{"my-skill": os.DirFS(srcDir)})

		// Assert
		if got := readFile(t, filepath.Join(skillsDir, "my-skill", "SKILL.md")); got != "# New\n" {
			t.Errorf("SKILL.md = %q, want %q", got, "# New\n")
		}

		if got := readFile(t, filepath.Join(skillsDir, "my-skill", "new-file")); got != "new content\n" {
			t.Errorf("new-file = %q, want %q", got, "new content\n")
		}

		if _, err := os.Stat(filepath.Join(skillsDir, "my-skill", "old-file")); !errors.Is(err, os.ErrNotExist) {
			t.Error("old-file should have been removed")
		}

		if entries, _ := os.ReadDir(skillsDir); len(entries) != 1 {
			t.Errorf("skills dir = %v, want only my-skill after commit", entries)
		}
	})

	t.Run("スキルのディレクトリがないとき、新しく作られる", func(t *testing.T) {
		t.Parallel()
		// Arrange
		skillsDir := t.TempDir()
		srcDir := t.TempDir()
		testutil.WriteFiles(t, srcDir, map[string]string{"SKILL.md": "# Brand New\n"})

		// Act
		replace(t, skillsDir, map[string]fs.FS{"brand-new": os.DirFS(srcDir)})

		// Assert
		if got := readFile(t, filepath.Join(skillsDir, "brand-new", "SKILL.md")); got != "# Brand New\n" {
			t.Errorf("SKILL.md = %q, want %q", got, "# Brand New\n")
		}
	})

	t.Run("置き換えた後に rollback したとき、置き換え前の内容に戻り新しいスキルは残らない", func(t *testing.T) {
		t.Parallel()
		// Arrange
		skillsDir := t.TempDir()
		srcDir := t.TempDir()
		testutil.WriteFiles(t, skillsDir, map[string]string{"old/SKILL.md": "# Old\n"})
		testutil.WriteFiles(t, srcDir, map[string]string{"SKILL.md": "# New\n"})

		_, rollback, err := skillfs.NewWorkspace(skillsDir).Replace(map[string]fs.FS{"old": os.DirFS(srcDir), "new": os.DirFS(srcDir)})
		if err != nil {
			t.Fatal(err)
		}

		// Act
		err = rollback()
		// Assert
		if err != nil {
			t.Fatalf("rollback() error = %v", err)
		}

		if got := readFile(t, filepath.Join(skillsDir, "old", "SKILL.md")); got != "# Old\n" {
			t.Errorf("old/SKILL.md = %q, want %q", got, "# Old\n")
		}

		var names []string

		entries, _ := os.ReadDir(skillsDir)
		for _, e := range entries {
			names = append(names, e.Name())
		}

		if !slices.Equal(names, []string{"old"}) {
			t.Errorf("skills dir = %v, want [old]", names)
		}
	})

	t.Run("入力が空のとき、エラーを返してインストール先は壊れない", func(t *testing.T) {
		t.Parallel()
		// Arrange
		skillsDir := t.TempDir()
		testutil.WriteFiles(t, skillsDir, map[string]string{"keep/SKILL.md": "# Keep\n"})

		// Act
		_, _, err := skillfs.NewWorkspace(skillsDir).Replace(nil)

		// Assert
		if err == nil {
			t.Fatal("expected error for empty input")
		}

		if got := readFile(t, filepath.Join(skillsDir, "keep", "SKILL.md")); got != "# Keep\n" {
			t.Errorf("keep/SKILL.md = %q, want unchanged", got)
		}
	})
}
