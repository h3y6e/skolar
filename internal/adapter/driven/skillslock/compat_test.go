package skillslock_test

import (
	"bytes"
	_ "embed"
	"os"
	"path/filepath"
	"testing"
	"time"

	skillslock "github.com/h3y6e/skolar/internal/adapter/driven/skillslock"
)

// v2-skills-lock.json は vercel-labs/skills v1.10.0 の stringifyLock と同じ処理で書いた
//
//go:embed testdata/v2-skills-lock.json
var v2Fixture []byte

func writeFixture(t *testing.T, data []byte) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), skillslock.FileName)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestVercelV2Compat(t *testing.T) {
	t.Parallel()

	t.Run("vercel-labs/skills v1.10.0 が書いたロックファイルを読んで書き戻すとき、内容はバイト単位で変わらない", func(t *testing.T) {
		t.Parallel()

		// Arrange
		path := writeFixture(t, v2Fixture)

		// Act
		err := skillslock.Update(path, func(*skillslock.File) error { return nil })
		// Assert
		if err != nil {
			t.Fatal(err)
		}

		if got, _ := os.ReadFile(path); !bytes.Equal(got, v2Fixture) {
			t.Errorf("書き戻した内容が異なる:\n%s", got)
		}
	})

	t.Run("ローカルのソースを読むとき、ロックファイルのディレクトリからの絶対パスになる", func(t *testing.T) {
		t.Parallel()

		// Arrange
		path := writeFixture(t, v2Fixture)

		// Act
		f, err := skillslock.ReadFile(path)

		// Assert
		if want := filepath.Join(filepath.Dir(path), "vendor", "skills"); err != nil || f.Skills["local"].Source != want {
			t.Errorf("source = %q, %v, want %q", f.Skills["local"].Source, err, want)
		}
	})

	t.Run("以前の skolar が file:// の URL を local として記録したとき、書き戻しても URL は変わらない", func(t *testing.T) {
		t.Parallel()

		// Arrange
		path := writeFixture(t, []byte(`{"version":2,"skills":{"a":{"computedHash":"h","source":"file:///tmp/bare","sourceType":"local"}}}`))

		// Act
		err := skillslock.Update(path, func(*skillslock.File) error { return nil })

		// Assert
		if f, readErr := skillslock.ReadFile(path); err != nil || readErr != nil || f.Skills["a"].Source != "file:///tmp/bare" {
			t.Errorf("source = %q, %v, %v, want file:///tmp/bare", f.Skills["a"].Source, err, readErr)
		}
	})

	t.Run("JSON の後に余分なデータがあるとき、読み込みは失敗する", func(t *testing.T) {
		t.Parallel()

		// Arrange
		path := writeFixture(t, []byte(`{"version":2,"skills":{}}{"version":2,"skills":{}}`))

		// Act
		_, err := skillslock.ReadFile(path)

		// Assert
		if err == nil {
			t.Error("ReadFile() error = nil, want trailing data rejected")
		}
	})

	t.Run("skolar が扱うフィールドが文字列でないとき、読み込みは失敗する", func(t *testing.T) {
		t.Parallel()

		// Arrange
		path := writeFixture(t, []byte(`{"version":2,"skills":{"a":{"computedHash":"h","ref":null,"source":"o/r","sourceType":"github"}}}`))

		// Act
		_, err := skillslock.ReadFile(path)

		// Assert
		if err == nil {
			t.Error("ReadFile() error = nil, want ref rejected")
		}
	})

	t.Run("バージョンが未知のとき、読み込みは失敗する", func(t *testing.T) {
		t.Parallel()

		// Arrange
		path := writeFixture(t, []byte(`{"version":3,"skills":{}}`))

		// Act
		_, err := skillslock.ReadFile(path)

		// Assert
		if err == nil {
			t.Error("ReadFile() error = nil, want unsupported version")
		}
	})
}

func TestWriteFileSymlink(t *testing.T) {
	t.Parallel()

	t.Run("ロックファイルがリンクのとき、書き込みはリンクを残してリンク先を書き換える", func(t *testing.T) {
		t.Parallel()

		// Arrange
		target := writeFixture(t, []byte(`{"version":2,"skills":{}}`))
		link := filepath.Join(t.TempDir(), skillslock.FileName)

		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}

		// Act
		err := skillslock.Update(link, func(f *skillslock.File) error {
			f.Skills["a"] = skillslock.Entry{Source: "o/r", SourceType: skillslock.SourceGitHub, ComputedHash: "h"}
			return nil
		})
		// Assert
		if err != nil {
			t.Fatal(err)
		}

		if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("Lstat(link) = %v, %v, want a symlink", info, err)
		}

		if f, err := skillslock.ReadFile(target); err != nil || f.Skills["a"].Source != "o/r" {
			t.Errorf("target = %+v, %v, want entry a", f, err)
		}
	})
}

func TestUpdateMutex(t *testing.T) {
	t.Parallel()

	t.Run("別のプロセスがミューテックスを持つとき、更新は解放を待ってから書き込む", func(t *testing.T) {
		t.Parallel()

		// Arrange
		path := writeFixture(t, []byte(`{"version":2,"skills":{}}`))
		mutex := path + ".lock"

		if err := os.WriteFile(mutex, nil, 0o644); err != nil {
			t.Fatal(err)
		}

		released := time.Now().Add(200 * time.Millisecond)

		go func() {
			time.Sleep(time.Until(released))

			_ = os.Remove(mutex)
		}()

		// Act
		err := skillslock.Update(path, func(*skillslock.File) error { return nil })

		// Assert
		if err != nil || time.Now().Before(released) {
			t.Errorf("Update() = %v, finished before the mutex was released: %v", err, time.Now().Before(released))
		}

		if _, err := os.Stat(mutex); !os.IsNotExist(err) {
			t.Errorf("mutex remains: %v", err)
		}
	})

	t.Run("ミューテックスがクラッシュしたプロセスの残したものとき、更新はそれを外して書き込む", func(t *testing.T) {
		t.Parallel()

		// Arrange
		path := writeFixture(t, []byte(`{"version":2,"skills":{}}`))
		mutex := path + ".lock"

		if err := os.WriteFile(mutex, nil, 0o644); err != nil {
			t.Fatal(err)
		}

		old := time.Now().Add(-time.Minute)
		if err := os.Chtimes(mutex, old, old); err != nil {
			t.Fatal(err)
		}

		// Act
		err := skillslock.Update(path, func(*skillslock.File) error { return nil })
		// Assert
		if err != nil {
			t.Errorf("Update() = %v, want the stale mutex broken", err)
		}
	})
}
