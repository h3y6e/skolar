package skillslock_test

import (
	"path/filepath"
	"testing"

	skillslock "github.com/h3y6e/skolar/internal/adapter/driven/skillslock"
	"github.com/h3y6e/skolar/internal/domain"
)

func TestStoreAccepts(t *testing.T) {
	t.Parallel()

	t.Run("ロックファイルがなくソースが github のとき、gh skill 形式に譲るため受け付けない", func(t *testing.T) {
		t.Parallel()
		// Arrange
		store := skillslock.NewStore(filepath.Join(t.TempDir(), ".agents", "skills"))

		// Act
		err := store.Accepts(domain.Source{Type: domain.SourceGitHub})

		// Assert
		if err == nil {
			t.Error("Accepts() = nil, want refusal")
		}
	})

	t.Run("ロックファイルがあるとき、github のソースでもロックファイル形式で受け付ける", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir := filepath.Join(t.TempDir(), ".agents", "skills")
		if err := skillslock.WriteFile(skillslock.FilePath(dir), skillslock.File{Version: skillslock.Version}); err != nil {
			t.Fatal(err)
		}

		// Act
		err := skillslock.NewStore(dir).Accepts(domain.Source{Type: domain.SourceGitHub})
		// Assert
		if err != nil {
			t.Errorf("Accepts() = %v, want nil", err)
		}
	})

	t.Run("ソースが github でないとき、更新を追跡できるようロックファイル形式で受け付ける", func(t *testing.T) {
		t.Parallel()
		// Arrange
		store := skillslock.NewStore(filepath.Join(t.TempDir(), ".agents", "skills"))

		// Act
		for _, sourceType := range []domain.SourceType{domain.SourceLocal, domain.SourceGitLab, domain.SourceGit} {
			// Assert
			if err := store.Accepts(domain.Source{Type: sourceType}); err != nil {
				t.Errorf("Accepts(%q) = %v, want nil", sourceType, err)
			}
		}
	})
}
