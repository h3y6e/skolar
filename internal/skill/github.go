package skill

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
)

// repositoryID は GitHub の REST API で repoURL のリポジトリの ID を返す。トークンは gh と同じ
// 環境変数から読み、github.com のトークンをほかのホストへは送らない
func repositoryID(ctx context.Context, repoURL string) (string, error) {
	u, err := url.Parse(repoURL)
	if err != nil {
		return "", err
	}

	source, err := OwnerRepoFromURL(repoURL)
	if err != nil {
		return "", err
	}

	api := "https://api.github.com"
	token := cmp.Or(os.Getenv("GH_TOKEN"), os.Getenv("GITHUB_TOKEN"))

	if u.Host != "github.com" {
		api = "https://" + u.Host + "/api/v3"
		token = cmp.Or(os.Getenv("GH_ENTERPRISE_TOKEN"), os.Getenv("GITHUB_ENTERPRISE_TOKEN"))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api+"/repos/"+source, nil)
	if err != nil {
		return "", err
	}

	req.Header.Set("Accept", "application/vnd.github+json")

	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := http.DefaultClient.Do(req)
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
