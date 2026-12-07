package apm_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/h3y6e/skolar/internal/adapter/driven/apm"
	"github.com/h3y6e/skolar/internal/domain"
)

// lockYAML は apm 0.39.4 が 2 つのターゲットに配置したときに書く形のロックファイルである
const lockYAML = `lockfile_version: '4'
apm_version: 0.39.4
manifest_targets: [agent-skills, claude]
dependencies:
- repo_url: h3y6e/skolar-fixtures
  host: github.com
  resolved_commit: a53fc537637796c7e77a895397821072886270f8
  package_type: marketplace_plugin
  deployed_files:
  - .agents/skills/alpha
  - .agents/skills/alpha/SKILL.md
  - .agents/skills/alpha/references/notes.md
  - .agents/skills/skolar-fixtures
  - .agents/skills/skolar-fixtures/SKILL.md
  - .claude/skills/alpha
  - .claude/skills/alpha/SKILL.md
  deployed_file_hashes:
    .agents/skills/alpha/SKILL.md: sha256:aaa
    .agents/skills/alpha/references/notes.md: sha256:bbb
    .agents/skills/skolar-fixtures/SKILL.md: sha256:ccc
    .claude/skills/alpha/SKILL.md: sha256:ddd
- repo_url: acme/review
  host: gitlab.com
  resolved_ref: v2.0.0
  resolved_commit: 0123456789abcdef0123456789abcdef01234567
  virtual_path: skills/review
  future_field: kept
  deployed_files:
  - .agents/skills/review/
  - .agents/skills/review/SKILL.md
  deployed_file_hashes:
    .agents/skills/review/SKILL.md: sha256:eee
local_deployed_files:
- .agents/skills/mine/SKILL.md
local_deployed_file_hashes:
  .agents/skills/mine/SKILL.md: sha256:fff
mcp_servers: [github]
`

func writeLock(t *testing.T, content string) string {
	t.Helper()

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, apm.FileName), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	return root
}

func load(t *testing.T, dir string) map[string]domain.Record {
	t.Helper()

	rs, err := apm.NewReader(dir).Load(t.Context())
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	m := map[string]domain.Record{}
	for _, r := range rs {
		m[r.Name] = r
	}

	return m
}

func TestReaderLoad(t *testing.T) {
	t.Parallel()

	t.Run("パッケージが複数のターゲットに配置されたとき、読み取りはスキルディレクトリの下のファイルだけを記録にする", func(t *testing.T) {
		t.Parallel()
		// Arrange
		root := writeLock(t, lockYAML)

		// Act
		agents := load(t, filepath.Join(root, ".agents", "skills"))
		claude := load(t, filepath.Join(root, ".claude", "skills"))

		// Assert
		want := domain.FileHashes{"SKILL.md": "sha256:aaa", "references/notes.md": "sha256:bbb"}
		if got := agents["alpha"].Integrity; got.String() != want.String() {
			t.Errorf("agents alpha = %v, want %v", got, want)
		}

		if got := claude["alpha"].Integrity; len(claude) != 1 || got.String() != (domain.FileHashes{"SKILL.md": "sha256:ddd"}).String() {
			t.Errorf("claude = %+v, want only alpha with its own hash", claude)
		}
	})

	t.Run("依存を読むとき、ソースはリポジトリ、ref、コミットと、パッケージ名のスキルならパッケージのディレクトリを記録する", func(t *testing.T) {
		t.Parallel()
		// Arrange
		root := writeLock(t, lockYAML)

		// Act
		got := load(t, filepath.Join(root, ".agents", "skills"))

		// Assert
		for name, want := range map[string]domain.Source{
			"alpha":           {Type: domain.SourceGitHub, Repo: "h3y6e/skolar-fixtures", Commit: "a53fc537637796c7e77a895397821072886270f8"},
			"skolar-fixtures": {Type: domain.SourceGitHub, Repo: "h3y6e/skolar-fixtures", Commit: "a53fc537637796c7e77a895397821072886270f8", Path: "."},
			"review":          {Type: domain.SourceGitLab, Repo: "acme/review", Ref: "v2.0.0", Commit: "0123456789abcdef0123456789abcdef01234567", Path: "skills/review"},
		} {
			if got[name].Source != want {
				t.Errorf("%s: Source = %+v, want %+v", name, got[name].Source, want)
			}
		}
	})

	t.Run("プロジェクト自身が配置したスキルのとき、読み取りは更新しない固定のスキルとして記録する", func(t *testing.T) {
		t.Parallel()
		// Arrange
		root := writeLock(t, lockYAML)

		// Act
		got := load(t, filepath.Join(root, ".agents", "skills"))["mine"]

		// Assert
		if !got.Pinned || got.Source.Type != domain.SourceLocal || got.Integrity.String() != (domain.FileHashes{"SKILL.md": "sha256:fff"}).String() {
			t.Errorf("mine = %+v, want a pinned local record with its hash", got)
		}
	})

	t.Run("ロックファイルがないとき、読み取りは記録を返さない", func(t *testing.T) {
		t.Parallel()

		// Act
		got := load(t, filepath.Join(t.TempDir(), ".agents", "skills"))

		// Assert
		if len(got) != 0 {
			t.Errorf("Load() = %+v, want none", got)
		}
	})

	t.Run("対応していない lockfile_version のとき、読み取りはエラーを返す", func(t *testing.T) {
		t.Parallel()
		// Arrange
		root := writeLock(t, "lockfile_version: '5'\ndependencies: []\n")

		// Act
		_, err := apm.NewReader(filepath.Join(root, ".agents", "skills")).Load(t.Context())

		// Assert
		if err == nil {
			t.Error("Load() error = nil, want unsupported version")
		}
	})
}

func TestReaderLoadEdgeEntries(t *testing.T) {
	t.Parallel()

	t.Run("deployed_files に直下のファイル、親を指すパス、ハッシュのないスキルがあるとき、読み取りはスキルのディレクトリだけを記録にしてハッシュのないものを壊れた記録にする", func(t *testing.T) {
		t.Parallel()
		// Arrange
		root := writeLock(t, `lockfile_version: '2'
dependencies:
- repo_url: git@github.com:acme/skills.git
  resolved_commit: 0123456789abcdef0123456789abcdef01234567
  deployed_files:
  - .agents/skills/README.md
  - .agents/skills/../escape/SKILL.md
  - .agents/skills/nohash
  - .agents/skills/nohash/SKILL.md
`)

		// Act
		got := load(t, filepath.Join(root, ".agents", "skills"))

		// Assert
		if len(got) != 1 || got["nohash"].Invalid == "" {
			t.Fatalf("Load() = %+v, want only nohash as an invalid record", got)
		}

		if src := got["nohash"].Source; src.Type != domain.SourceGit || src.Repo != "git@github.com:acme/skills.git" {
			t.Errorf("Source = %+v, want the SCP URL as a git source", src)
		}
	})
}
