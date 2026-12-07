package skillslock_test

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	skillslock "github.com/h3y6e/skolar/internal/adapter/driven/skillslock"
	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/testutil"
)

func TestStorePut(t *testing.T) {
	t.Parallel()

	record := domain.Record{
		Name:      "alpha",
		Upstream:  "alpha",
		Source:    domain.Source{Type: domain.SourceGitHub, Repo: "h3y6e/spec-skills", Commit: "c0ffee", Path: "skills/alpha"},
		Integrity: domain.ContentHash("hash"),
	}

	t.Run("ロックファイルがないとき、記録を書くとそのエントリを持つ v2 のロックファイルが作られる", func(t *testing.T) {
		t.Parallel()
		// Arrange
		skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")

		// Act
		err := skillslock.NewStore(skillsDir).Put(t.Context(), []domain.Record{record})
		// Assert
		if err != nil {
			t.Fatalf("Put() error = %v", err)
		}

		lf, err := skillslock.ReadFile(skillslock.FilePath(skillsDir))
		if err != nil {
			t.Fatalf("read lockfile: %v", err)
		}

		want := skillslock.Entry{Source: "h3y6e/spec-skills", SourceType: "github", SkillPath: "skills/alpha/SKILL.md", Commit: "c0ffee", ComputedHash: "hash"}
		if lf.Version != skillslock.Version || !reflect.DeepEqual(lf.Skills["alpha"], want) {
			t.Errorf("lockfile = %+v, want version %d with alpha %+v", lf, skillslock.Version, want)
		}
	})

	t.Run("ロックファイルがすでにあるとき、記録を書くと既存のエントリに追加される", func(t *testing.T) {
		t.Parallel()
		// Arrange
		skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")
		existing := skillslock.File{Version: skillslock.Version, Skills: map[string]skillslock.Entry{
			"old-skill": {Source: "other/repo", SourceType: "github", ComputedHash: "existing-hash"},
		}}

		if err := skillslock.WriteFile(skillslock.FilePath(skillsDir), existing); err != nil {
			t.Fatal(err)
		}

		// Act
		err := skillslock.NewStore(skillsDir).Put(t.Context(), []domain.Record{record})
		// Assert
		if err != nil {
			t.Fatalf("Put() error = %v", err)
		}

		lf, err := skillslock.ReadFile(skillslock.FilePath(skillsDir))
		if err != nil {
			t.Fatalf("read lockfile: %v", err)
		}

		if _, ok := lf.Skills["old-skill"]; !ok {
			t.Error("expected old-skill entry to be preserved")
		}

		if _, ok := lf.Skills["alpha"]; !ok {
			t.Error("expected alpha entry to be added")
		}
	})

	t.Run("ローカルのソースの記録を書くとき、vercel-labs/skills と同じくコミットは記録されない", func(t *testing.T) {
		t.Parallel()
		// Arrange
		skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")
		local := record
		local.Source = domain.Source{Type: domain.SourceLocal, Repo: filepath.Join(t.TempDir(), "src"), Commit: "c0ffee", Path: "skills/alpha"}

		// Act
		err := skillslock.NewStore(skillsDir).Put(t.Context(), []domain.Record{local})
		// Assert
		if err != nil {
			t.Fatalf("Put() error = %v", err)
		}

		lf, err := skillslock.ReadFile(skillslock.FilePath(skillsDir))
		if err != nil || lf.Skills["alpha"].Commit != "" {
			t.Errorf("alpha = %+v, %v, want no commit", lf.Skills["alpha"], err)
		}
	})
}

func TestStoreLoadMigratesV1(t *testing.T) {
	t.Run("v1 のロックファイルの記録を読むとき、v1 のハッシュと一致するスキルだけ v2 のハッシュになり、それ以外は空になる", func(t *testing.T) {
		// Arrange
		skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")
		testutil.WriteFiles(t, filepath.Join(skillsDir, "kept"), map[string]string{
			"a.md":           "lower\n",
			"B.md":           "upper\n",
			"sub/c.md":       "c\n",
			".git/x":         "x\n",
			"node_modules/y": "y\n",
			"SKILL.md":       "---\nname: s\n---\n",
		})

		if err := os.Symlink("a.md", filepath.Join(skillsDir, "kept", "link.md")); err != nil {
			t.Fatal(err)
		}

		testutil.WriteFiles(t, filepath.Join(skillsDir, "edited"), map[string]string{"SKILL.md": "# edited\n"})

		// vercel-labs/skills 1.7.1 が kept のツリーに記録した v1 の computedHash
		v1 := "1e24b5bad76e4407e826d1f77a4fc083e12624207ac199d5a94efe24218e6959"
		testutil.WriteFiles(t, filepath.Dir(skillslock.FilePath(skillsDir)), map[string]string{skillslock.FileName: `{"version":1,"skills":{` +
			`"kept":{"source":"o/r","sourceType":"github","computedHash":"` + v1 + `"},` +
			`"edited":{"source":"o/r","sourceType":"github","computedHash":"` + v1 + `"},` +
			`"missing":{"source":"o/r","sourceType":"github","computedHash":"` + v1 + `"}}}`})

		want, err := domain.ComputeHash(os.DirFS(filepath.Join(skillsDir, "kept")))
		if err != nil {
			t.Fatal(err)
		}

		// Act
		rs, err := skillslock.NewStore(skillsDir).Load(t.Context())

		// Assert
		if err != nil || len(rs) != 3 {
			t.Fatalf("Load() = %+v, %v, want 3 records", rs, err)
		}

		got := map[string]string{}
		for _, r := range rs {
			got[r.Name] = r.Integrity.String()
		}

		if wantHashes := map[string]string{"kept": want, "edited": "", "missing": ""}; !maps.Equal(got, wantHashes) {
			t.Errorf("computedHash = %v, want %v", got, wantHashes)
		}
	})
}
