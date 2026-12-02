package skill_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/h3y6e/skolar/internal/skill"
	"github.com/h3y6e/skolar/internal/testutil"
)

const fixtureRepoURL = "https://github.com/h3y6e/fixture"

func stubGitHub(t *testing.T, bareURL string, status int, release string) {
	t.Helper()

	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url."+bareURL+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", fixtureRepoURL)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/h3y6e/fixture/releases/latest" {
			http.NotFound(w, r)

			return
		}

		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"tag_name": release})
	}))
	t.Cleanup(srv.Close)

	t.Setenv("GH_TOKEN", "test")

	orig := skill.GitHubAPIURL
	skill.GitHubAPIURL = srv.URL

	t.Cleanup(func() { skill.GitHubAPIURL = orig })
}

func initRepoWithTags(t *testing.T, tags ...string) string {
	t.Helper()

	work := testutil.InitWorkRepo(t)
	testutil.Commit(t, work, "tagged", map[string]string{"skills/alpha/SKILL.md": "# Tagged\n"})

	for _, tag := range tags {
		testutil.Git(t, work, "tag", tag)
	}

	testutil.Commit(t, work, "main", map[string]string{"skills/alpha/SKILL.md": "# Main\n"})

	return testutil.BareClone(t, work)
}

func TestResolveLatest(t *testing.T) {
	t.Run("最新リリースが semver でないタグを指すとき、解決はそのタグを返す", func(t *testing.T) {
		// Arrange
		stubGitHub(t, initRepoWithTags(t, "v9.0.0", "waxa-v0.4.1"), http.StatusOK, "waxa-v0.4.1")

		// Act
		got, err := skill.ResolveLatest(t.Context(), "h3y6e/fixture", fixtureRepoURL, "")

		// Assert
		if err != nil || got.Full != "refs/tags/waxa-v0.4.1" {
			t.Errorf("ResolveLatest() = %+v, %v, want refs/tags/waxa-v0.4.1", got, err)
		}
	})

	t.Run("semver タグがあってもリリースがないとき、解決はデフォルトブランチを返す", func(t *testing.T) {
		// Arrange
		stubGitHub(t, initRepoWithTags(t, "v0.1.2"), http.StatusNotFound, "")

		// Act
		got, err := skill.ResolveLatest(t.Context(), "h3y6e/fixture", fixtureRepoURL, "")

		// Assert
		if err != nil || got.Full != "refs/heads/main" {
			t.Errorf("ResolveLatest() = %+v, %v, want refs/heads/main", got, err)
		}
	})

	t.Run("タグもリリースもないとき、解決はデフォルトブランチを返す", func(t *testing.T) {
		// Arrange
		stubGitHub(t, initRepoWithTags(t), http.StatusNotFound, "")

		// Act
		got, err := skill.ResolveLatest(t.Context(), "h3y6e/fixture", fixtureRepoURL, "")

		// Assert
		if err != nil || got.Full != "refs/heads/main" {
			t.Errorf("ResolveLatest() = %+v, %v, want refs/heads/main", got, err)
		}
	})

	t.Run("最新リリースの API が 404 以外のエラーを返すとき、解決はデフォルトブランチに落ちず失敗する", func(t *testing.T) {
		// Arrange
		stubGitHub(t, initRepoWithTags(t), http.StatusInternalServerError, "")

		// Act
		_, err := skill.ResolveLatest(t.Context(), "h3y6e/fixture", fixtureRepoURL, "")

		// Assert
		if err == nil {
			t.Error("ResolveLatest() error = nil, want the API error")
		}
	})

	t.Run("ref を渡したとき、解決はリリースを見ずにその ref を返す", func(t *testing.T) {
		// Arrange
		stubGitHub(t, initRepoWithTags(t, "v0.1.2"), http.StatusInternalServerError, "")

		// Act
		got, err := skill.ResolveLatest(t.Context(), "h3y6e/fixture", fixtureRepoURL, "v0.1.2")

		// Assert
		if err != nil || got.Full != "refs/tags/v0.1.2" {
			t.Errorf("ResolveLatest() = %+v, %v, want refs/tags/v0.1.2", got, err)
		}
	})
}
