package cli_test

import (
	"path/filepath"
	"strings"
	"testing"

	skillslock "github.com/h3y6e/skolar/internal/adapter/driven/skillslock"
	"github.com/h3y6e/skolar/internal/testutil"
)

func TestLockfileCommit(t *testing.T) {
	t.Run("スキルを追加して上流の変更で更新したとき、commit は内容を取得したコミットになり、skolar の扱わないフィールドは残る", func(t *testing.T) {
		// Arrange
		work := testutil.InitWorkRepo(t)
		testutil.Commit(t, work, "v1", map[string]string{"skills/alpha/SKILL.md": "# Alpha v1\n"})
		bareURL := testutil.BareClone(t, work)
		bare := strings.TrimPrefix(bareURL, "file://")
		skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")
		lockPath := skillslock.FilePath(skillsDir)
		addSkills(t, "-d", skillsDir, bareURL)

		added, err := skillslock.ReadFile(lockPath)
		if err != nil {
			t.Fatal(err)
		}

		v1 := strings.TrimSpace(testutil.Git(t, bare, "rev-parse", "HEAD"))
		if added.Skills["alpha"].Commit != v1 {
			t.Fatalf("commit after add = %q, want %s", added.Skills["alpha"].Commit, v1)
		}

		if err := skillslock.Update(lockPath, func(f *skillslock.File) error {
			e := f.Skills["alpha"]
			e.Extra = map[string]any{"installMode": "copy"}
			f.Skills["alpha"] = e

			return nil
		}); err != nil {
			t.Fatal(err)
		}

		testutil.Commit(t, work, "v2", map[string]string{"skills/alpha/SKILL.md": "# Alpha v2\n"})
		testutil.Git(t, work, "push", "--quiet", bare, "main")

		// Act
		_, err = runSkills(t, "update", "-y", "-d", skillsDir)
		// Assert
		if err != nil {
			t.Fatal(err)
		}

		got, err := skillslock.ReadFile(lockPath)
		if err != nil {
			t.Fatal(err)
		}

		v2 := strings.TrimSpace(testutil.Git(t, bare, "rev-parse", "HEAD"))
		if e := got.Skills["alpha"]; e.Commit != v2 || e.ComputedHash == added.Skills["alpha"].ComputedHash || e.Extra["installMode"] != "copy" {
			t.Errorf("entry = %+v, want commit %s, a new hash and installMode kept", e, v2)
		}
	})
}
