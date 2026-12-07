package ghskill_test

import (
	"path/filepath"
	"testing"

	"github.com/h3y6e/skolar/internal/adapter/driven/ghskill"
	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/testutil"
)

func writeGHSkill(t *testing.T, skillsDir, name string, meta domain.SourceMetadata) {
	t.Helper()

	content, err := domain.InjectSourceMetadata("# "+name+"\n", meta)
	if err != nil {
		t.Fatalf("InjectSourceMetadata() error = %v", err)
	}

	testutil.WriteFiles(t, skillsDir, map[string]string{name + "/SKILL.md": content})
}

func TestScanInstalledSkills(t *testing.T) {
	t.Parallel()

	githubMeta := domain.SourceMetadata{
		RepoURL: "https://github.com/h3y6e/agent-skills",
		Ref:     "refs/tags/v2026.7.1",
		TreeSHA: "7a5507a41b20be505102f26e6b75927edd1493fd",
		Path:    "skills/creating-issues",
	}

	t.Run("dir に github のメタデータを持つスキルがあるとき、走査は名前順に返す", func(t *testing.T) {
		t.Parallel()
		// Arrange
		skillsDir := t.TempDir()
		writeGHSkill(t, skillsDir, "zeta", githubMeta)
		writeGHSkill(t, skillsDir, "alpha", githubMeta)

		// Act
		installed, err := ghskill.ScanInstalledSkills(skillsDir)
		// Assert
		if err != nil {
			t.Fatalf("ScanInstalledSkills() error = %v", err)
		}

		if len(installed) != 2 || installed[0].Name != "alpha" || installed[1].Name != "zeta" {
			t.Fatalf("installed = %+v, want alpha, zeta", installed)
		}

		if installed[0].Meta.RepoURL != githubMeta.RepoURL || installed[0].Dir != filepath.Join(skillsDir, "alpha") {
			t.Errorf("alpha = %+v", installed[0])
		}
	})

	t.Run("SKILL.md にソースのメタデータがないとき、そのスキルは返らない", func(t *testing.T) {
		t.Parallel()
		// Arrange
		skillsDir := t.TempDir()
		testutil.WriteFiles(t, skillsDir, map[string]string{"plain/SKILL.md": "---\nname: plain\n---\n# Plain\n"})

		// Act
		installed, err := ghskill.ScanInstalledSkills(skillsDir)
		// Assert
		if err != nil || len(installed) != 0 {
			t.Errorf("ScanInstalledSkills() = %+v, %v, want none", installed, err)
		}
	})

	t.Run("SKILL.md のフロントマターが不正なとき、そのスキルはスキップされる", func(t *testing.T) {
		t.Parallel()
		// Arrange
		skillsDir := t.TempDir()
		testutil.WriteFiles(t, skillsDir, map[string]string{"broken/SKILL.md": "---\n: : invalid\n---\n# Broken\n"})
		writeGHSkill(t, skillsDir, "valid", githubMeta)

		// Act
		installed, err := ghskill.ScanInstalledSkills(skillsDir)
		// Assert
		if err != nil || len(installed) != 1 || installed[0].Name != "valid" {
			t.Errorf("ScanInstalledSkills() = %+v, %v, want only the valid skill", installed, err)
		}
	})

	t.Run("dir が存在しないとき、走査はスキルもエラーも返さない", func(t *testing.T) {
		t.Parallel()
		// Act
		installed, err := ghskill.ScanInstalledSkills(filepath.Join(t.TempDir(), "does-not-exist"))
		// Assert
		if err != nil || len(installed) != 0 {
			t.Errorf("ScanInstalledSkills() = %+v, %v, want none", installed, err)
		}
	})
}
