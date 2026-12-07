package ghskill_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/h3y6e/skolar/internal/adapter/driven/ghskill"
	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/testutil"
)

func readInstalledMetadata(t *testing.T, skillsDir, name string) domain.SourceMetadata {
	t.Helper()

	meta, err := domain.ParseSourceMetadata(readFile(t, filepath.Join(skillsDir, name, "SKILL.md")))
	if err != nil {
		t.Fatalf("ParseSourceMetadata() error = %v", err)
	}

	return meta
}

func TestGHStorePut(t *testing.T) {
	t.Parallel()

	record := domain.Record{
		Name:      "foo",
		Upstream:  "foo",
		Source:    domain.Source{Type: domain.SourceGitHub, Repo: "h3y6e/agent-skills", Resolved: "refs/heads/main", Path: "skills/foo"},
		Integrity: domain.TreeSHA("7a5507a41b20be505102f26e6b75927edd1493fd"),
	}

	t.Run("github のソースの記録を書いたとき、SKILL.md にメタデータが注入されてロックファイルは書かれない", func(t *testing.T) {
		t.Parallel()
		// Arrange
		skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")
		testutil.WriteFiles(t, skillsDir, map[string]string{"foo/SKILL.md": "# Foo\n"})

		// Act
		err := ghskill.NewStore(skillsDir).Put(t.Context(), []domain.Record{record})
		// Assert
		if err != nil {
			t.Fatalf("Put() error = %v", err)
		}

		want := domain.SourceMetadata{
			RepoURL: "https://github.com/h3y6e/agent-skills", Ref: "refs/heads/main", TreeSHA: "7a5507a41b20be505102f26e6b75927edd1493fd", Path: "skills/foo",
		}
		if got := readInstalledMetadata(t, skillsDir, "foo"); got.RepoURL != want.RepoURL || got.Ref != want.Ref || got.TreeSHA != want.TreeSHA || got.Path != want.Path || got.Pinned != "" {
			t.Errorf("metadata = %+v, want %+v", got, want)
		}

		if _, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(skillsDir)), "skills-lock.json")); !os.IsNotExist(err) {
			t.Errorf("lockfile must not be written in gh format, stat err = %v", err)
		}
	})

	t.Run("記録に明示的な ref があるとき、メタデータはそれを固定として記録する", func(t *testing.T) {
		t.Parallel()
		// Arrange
		skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")
		testutil.WriteFiles(t, skillsDir, map[string]string{"foo/SKILL.md": "# Foo\n"})

		pinned := record
		pinned.Source.Ref, pinned.Source.Resolved = "v1.0.0", "refs/tags/v1.0.0"

		// Act
		err := ghskill.NewStore(skillsDir).Put(t.Context(), []domain.Record{pinned})
		// Assert
		if err != nil {
			t.Fatalf("Put() error = %v", err)
		}

		if got := readInstalledMetadata(t, skillsDir, "foo"); got.Pinned != "v1.0.0" || got.Ref != "refs/tags/v1.0.0" {
			t.Errorf("Pinned, Ref = %q, %q, want v1.0.0, refs/tags/v1.0.0", got.Pinned, got.Ref)
		}
	})
}

func TestGHStoreAccepts(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		typ     domain.SourceType
		wantErr bool
	}{
		{"ソースが github のとき、受け付ける", domain.SourceGitHub, false},
		{"ソースが github でないとき、エラーを返す", domain.SourceGitLab, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act
			err := ghskill.NewStore(t.TempDir()).Accepts(domain.Source{Type: tc.typ, Repo: "h3y6e/agent-skills"})

			// Assert
			if (err != nil) != tc.wantErr {
				t.Errorf("Accepts() error = %v, want error %v", err, tc.wantErr)
			}
		})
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
