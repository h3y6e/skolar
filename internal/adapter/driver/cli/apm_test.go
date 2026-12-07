package cli_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/h3y6e/skolar/internal/testutil"
)

// setupAPM は apm が alpha を 2 つのターゲットに配置した後のプロジェクトを作り、.agents/skills を返す
func setupAPM(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	skill := "---\nname: alpha\ndescription: d\n---\n# Alpha\n"
	testutil.WriteFiles(t, root, map[string]string{
		".agents/skills/alpha/SKILL.md": skill,
		".claude/skills/alpha/SKILL.md": skill,
	})

	sum := sha256.Sum256([]byte(skill))
	hash := "sha256:" + hex.EncodeToString(sum[:])
	lock := "lockfile_version: '4'\ndependencies:\n- repo_url: h3y6e/fixture\n  host: github.com\n  resolved_commit: a53fc537637796c7e77a895397821072886270f8\n" +
		"  deployed_files:\n  - .agents/skills/alpha\n  - .agents/skills/alpha/SKILL.md\n  - .claude/skills/alpha\n  - .claude/skills/alpha/SKILL.md\n" +
		"  deployed_file_hashes:\n    .agents/skills/alpha/SKILL.md: " + hash + "\n    .claude/skills/alpha/SKILL.md: " + hash + "\n"
	testutil.WriteFiles(t, root, map[string]string{"apm.lock.yaml": lock})

	return filepath.Join(root, ".agents", "skills")
}

func TestAPM(t *testing.T) {
	t.Run("apm が配置したスキルを一覧表示するとき、ソースは apm.lock.yaml の依存になる", func(t *testing.T) {
		// Arrange
		dir := setupAPM(t)

		// Act
		out, err := runSkills(t, "list", "--json", "-d", dir)

		// Assert
		var rec struct {
			Skills []struct {
				SkillName string `json:"skillName"`
				Source    string `json:"source"`
			} `json:"skills"`
		}
		if err != nil || json.Unmarshal([]byte(out), &rec) != nil || len(rec.Skills) != 1 || rec.Skills[0].Source != "h3y6e/fixture" {
			t.Errorf("list = %v, %s, want alpha from h3y6e/fixture", err, out)
		}
	})

	t.Run("apm が配置したファイルが変更されたとき、検証はオフラインでそのファイルを変更ありと報告し、ほかのターゲットは検証済みのままにする", func(t *testing.T) {
		// Arrange
		dir := setupAPM(t)
		if err := os.WriteFile(filepath.Join(dir, "alpha", "SKILL.md"), []byte("# edited\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		// Act
		agents, err := runVerifyJSON(t, dir)
		claude, claudeErr := runVerifyJSON(t, filepath.Join(filepath.Dir(filepath.Dir(dir)), ".claude", "skills"))

		// Assert
		if err == nil || len(agents.Results) != 1 || agents.Results[0].Status != "modified" || !slices.Equal(agents.Results[0].Files, []string{"SKILL.md"}) {
			t.Errorf("verify .agents = %+v, %v, want alpha modified in SKILL.md", agents, err)
		}

		if claudeErr != nil || len(claude.Results) != 1 || claude.Results[0].Status != "verified" {
			t.Errorf("verify .claude = %+v, %v, want alpha verified", claude, claudeErr)
		}
	})

	t.Run("apm が配置したスキルを削除しようとしたとき、削除は apm を案内して拒否し、ファイルもロックファイルも変えない", func(t *testing.T) {
		// Arrange
		dir := setupAPM(t)
		lockPath := filepath.Join(filepath.Dir(filepath.Dir(dir)), "apm.lock.yaml")

		before, err := os.ReadFile(lockPath)
		if err != nil {
			t.Fatal(err)
		}

		// Act
		out, err := runSkills(t, "remove", "-y", "alpha", "-d", dir)

		// Assert
		if err == nil || !strings.Contains(err.Error(), "apm") {
			t.Errorf("remove = %v, %s, want refusal naming apm", err, out)
		}

		after, _ := os.ReadFile(lockPath)
		if _, statErr := os.Stat(filepath.Join(dir, "alpha", "SKILL.md")); statErr != nil || string(after) != string(before) {
			t.Errorf("remove changed files: %v, lock changed = %t", statErr, string(after) != string(before))
		}
	})
}
