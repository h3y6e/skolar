package git

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/h3y6e/skolar/internal/testutil"
)

func vercelContent(t *testing.T, srcDir, dir string) fs.FS {
	t.Helper()

	root, err := os.OpenRoot(srcDir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = root.Close() })

	content, err := NewUpstream(nil, Vercel).content(root.FS())(dir)
	if err != nil {
		t.Fatal(err)
	}

	return content
}

func contentFiles(t *testing.T, fsys fs.FS) []string {
	t.Helper()

	var files []string

	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, p)
		}

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	slices.Sort(files)

	return files
}

func TestVercelContentRootSkill(t *testing.T) {
	t.Parallel()

	t.Run("スキルがリポジトリのルートのとき、インストールする内容は .git と vercel-labs/skills がスキップするファイルを含めない", func(t *testing.T) {
		t.Parallel()
		// Arrange
		srcDir := t.TempDir()
		testutil.WriteFiles(t, srcDir, map[string]string{
			"SKILL.md":            "---\nname: whole\ndescription: d\n---\n",
			"references/notes.md": "notes\n",
			"metadata.json":       "{}\n",
			"__pycache__/x.pyc":   "x\n",
			".git/HEAD":           "ref: refs/heads/main\n",
		})

		// Act
		content := vercelContent(t, srcDir, ".")

		// Assert
		if got, want := contentFiles(t, content), []string{"SKILL.md", "references/notes.md"}; !slices.Equal(got, want) {
			t.Errorf("content files = %v, want %v", got, want)
		}
	})
}

func TestVercelContentSymlinks(t *testing.T) {
	t.Parallel()

	t.Run("スキルがリポジトリの内外へリンクするとき、インストールする内容は内側のリンク先を保持し外側へのリンクを含めない", func(t *testing.T) {
		t.Parallel()
		// Arrange
		srcDir := t.TempDir()
		testutil.WriteFiles(t, srcDir, map[string]string{"skills/s/SKILL.md": "---\nname: s\ndescription: d\n---\n", "README.md": "readme\n"})

		secret := filepath.Join(t.TempDir(), "secret")
		if err := os.WriteFile(secret, []byte("secret\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		for target, link := range map[string]string{secret: "leak", "../../README.md": "readme.md"} {
			if err := os.Symlink(target, filepath.Join(srcDir, "skills", "s", link)); err != nil {
				t.Fatal(err)
			}
		}

		// Act
		content := vercelContent(t, srcDir, "skills/s")

		// Assert
		if got := contentFiles(t, content); !slices.Equal(got, []string{"SKILL.md", "readme.md"}) {
			t.Errorf("content files = %v, want [SKILL.md readme.md]", got)
		}

		if data, err := fs.ReadFile(content, "readme.md"); string(data) != "readme\n" {
			t.Errorf("readme.md = %q, %v, want the README content", data, err)
		}
	})

	t.Run("スキルがリポジトリ内のディレクトリへリンクするとき、インストールする内容はそのディレクトリを保持してそこへ戻るリンクで止まる", func(t *testing.T) {
		t.Parallel()
		// Arrange
		srcDir := t.TempDir()
		testutil.WriteFiles(t, srcDir, map[string]string{"skills/s/SKILL.md": "---\nname: s\ndescription: d\n---\n", "shared/ref.md": "ref\n"})

		for target, link := range map[string]string{"../../shared": "skills/s/refs", "../skills/s": "shared/back"} {
			if err := os.Symlink(target, filepath.Join(srcDir, filepath.FromSlash(link))); err != nil {
				t.Fatal(err)
			}
		}

		// Act
		content := vercelContent(t, srcDir, "skills/s")

		// Assert
		if got := contentFiles(t, content); !slices.Equal(got, []string{"SKILL.md", "refs/ref.md"}) {
			t.Errorf("content files = %v, want [SKILL.md refs/ref.md]", got)
		}
	})
}
