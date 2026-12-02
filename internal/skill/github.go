package skill

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

var apiClient = &http.Client{Timeout: 30 * time.Second}

// repositoryID は GitHub の REST API で repoURL のリポジトリの ID を返す。トークンは gh と同じ
// 環境変数か、なければ gh のログインから読む。非公開のリポジトリは認証なしでは見えないためである
func repositoryID(ctx context.Context, repoURL string) (string, error) {
	source, err := OwnerRepoFromURL(repoURL)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+source, nil)
	if err != nil {
		return "", err
	}

	req.Header.Set("Accept", "application/vnd.github+json")

	if token := githubToken(ctx); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := apiClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub API %s: %s", req.URL, resp.Status)
	}

	var repo struct {
		ID int64 `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&repo); err != nil {
		return "", fmt.Errorf("GitHub API %s: %w", req.URL, err)
	}

	return strconv.FormatInt(repo.ID, 10), nil
}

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
