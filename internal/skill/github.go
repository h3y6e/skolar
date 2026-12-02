package skill

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/h3y6e/skolar/internal/git"
)

// GitHubAPIURL は GitHub の REST API のベース URL である。テストでは差し替えられる
var GitHubAPIURL = "https://api.github.com"

var apiClient = &http.Client{Timeout: 30 * time.Second}

var errNotFound = errors.New("見つかりません")

// ResolveLatest は gh skill と同じく GitHub のリポジトリ source ("owner/repo") を cloneURL で
// clone するときの ref を解決する。ref が空なら最新リリースのタグに解決し、リリースがなければ
// デフォルトブランチに解決する
func ResolveLatest(ctx context.Context, source, cloneURL, ref string) (git.ResolvedRef, error) {
	if ref == "" {
		tag, err := latestReleaseTag(ctx, source)
		if err != nil {
			return git.ResolvedRef{}, err
		}

		if tag != "" {
			ref = "refs/tags/" + tag
		}
	}

	return git.ResolveDefault(ctx, cloneURL, ref)
}

func latestReleaseTag(ctx context.Context, source string) (string, error) {
	var release struct {
		TagName string `json:"tag_name"`
	}

	err := getGitHubRepo(ctx, source, "/releases/latest", &release)
	if errors.Is(err, errNotFound) {
		return "", nil
	}

	return release.TagName, err
}

func repositoryID(ctx context.Context, repoURL string) (string, error) {
	var repo struct {
		ID int64 `json:"id"`
	}

	source, err := OwnerRepoFromURL(repoURL)
	if err != nil {
		return "", err
	}

	if err := getGitHubRepo(ctx, source, "", &repo); err != nil {
		return "", err
	}

	return strconv.FormatInt(repo.ID, 10), nil
}

func getGitHubRepo(ctx context.Context, source, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, GitHubAPIURL+"/repos/"+source+path, nil)
	if err != nil {
		return err
	}

	req.Header.Set("Accept", "application/vnd.github+json")

	if token := githubToken(ctx); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := apiClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return fmt.Errorf("GitHub API %s: %w", req.URL, errNotFound)
	default:
		return fmt.Errorf("GitHub API %s: %s", req.URL, resp.Status)
	}

	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return fmt.Errorf("GitHub API %s: %w", req.URL, err)
	}

	return nil
}

// githubToken は gh と同じ環境変数か、なければ gh のログインからトークンを読む。非公開のリポジトリは認証なしでは見えないためである
func githubToken(ctx context.Context) string {
	if token := cmp.Or(os.Getenv("GH_TOKEN"), os.Getenv("GITHUB_TOKEN")); token != "" {
		return token
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "gh", "auth", "token", "--hostname", "github.com").Output()
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(out))
}
