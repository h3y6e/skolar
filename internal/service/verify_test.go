package service_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/h3y6e/skolar/internal/adapter/driven/git"
	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/port"
	"github.com/h3y6e/skolar/internal/service"
	"github.com/h3y6e/skolar/internal/testutil"
)

// stubGitHub は https://github.com/<canonical> の取得を bareURL に向け、GitHub API はリリースがないと答える
func stubGitHub(t *testing.T, canonical, bareURL string) {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/"+canonical {
			http.NotFound(w, r)

			return
		}

		_ = json.NewEncoder(w).Encode(map[string]int{"id": 1})
	}))
	t.Cleanup(srv.Close)

	t.Setenv("GH_TOKEN", "test")

	orig := git.GitHubAPIURL
	git.GitHubAPIURL = srv.URL

	t.Cleanup(func() { git.GitHubAPIURL = orig })

	t.Setenv("GIT_CONFIG_COUNT", "2")
	t.Setenv("GIT_CONFIG_KEY_0", "url."+bareURL+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://github.com/"+canonical)
	t.Setenv("GIT_CONFIG_KEY_1", "url."+bareURL+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_1", "https://github.com/"+canonical+".git")
}

func TestVerifyTrackedRootSkill(t *testing.T) {
	t.Run("ルートのスキルとその内側のスキルが 1 回の取得に由来するとき、両方が検証される", func(t *testing.T) {
		// Arrange
		stubGitHub(t, "o/r", testutil.BareRepo(t, map[string]string{
			"SKILL.md":              "---\nname: whole\ndescription: d\n---\n",
			"skills/alpha/SKILL.md": "# Alpha\n",
		}))

		cache := git.NewCache()

		t.Cleanup(func() { _ = cache.Close() })

		dir, ws := newWorkspace(t)
		svc := service.New(ws, ghStore(dir, git.NewUpstream(cache, git.GH)))

		err := svc.Add(t.Context(), port.AddRequest{
			Source:  "o/r",
			Skills:  []string{"whole", "alpha"},
			Status:  func(string) {},
			Confirm: func([]port.Install) (bool, error) { return true, nil },
		})
		if err != nil {
			t.Fatal(err)
		}

		// Act
		results, err := svc.Verify(t.Context(), nil)

		// Assert
		if err != nil || len(results) != 2 {
			t.Fatalf("results = %+v, %v", results, err)
		}

		for _, r := range results {
			if r.Status != domain.VerifyVerified {
				t.Errorf("%s: %s %v %s", r.SkillName, r.Status, r.Files, r.Reason)
			}
		}
	})
}
