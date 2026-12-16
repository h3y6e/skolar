package domain

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

const frontmatterDelimiter = "---"

// SourceMetadata はインストール済みスキルの出どころを表す。gh 互換ツール (gh skill) が
// SKILL.md のフロントマターに記録したものである
type SourceMetadata struct {
	RepoURL   string // metadata.github-repo。例: "https://github.com/owner/repo"
	Ref       string // metadata.github-ref。例: "refs/heads/main"、"refs/tags/v1.0.0"、コミット SHA
	TreeSHA   string // metadata.github-tree-sha
	Path      string // metadata.github-path。例: "skills/foo"
	Pinned    string // metadata.github-pinned (空なら固定なし)
	RepoID    string // metadata.github-repo-id。gh 2.106 がインストール時のリポジトリ ID を書く
	LocalPath string // metadata.local-path
	// Extra は skolar が扱わない github- のキーである。gh が版によって書き足し、gh skill update が
	// 読むことがあるので、update で書き換えるときもそのまま残す。add は残さない
	Extra map[string]any
}

// IsGitHub はスキルが GitHub リポジトリからインストールされたかを返す
func (m SourceMetadata) IsGitHub() bool { return m.RepoURL != "" }

// IsLocal はスキルがローカルのディレクトリからインストールされたかを返す
func (m SourceMetadata) IsLocal() bool { return m.LocalPath != "" }

// ParseSourceMetadata は SKILL.md の内容から gh 互換のソースのメタデータを読む。
// フロントマターがない内容はエラーなしでゼロ値のメタデータになる
func ParseSourceMetadata(content string) (SourceMetadata, error) {
	raw, _, err := parseFrontmatter(content)
	if err != nil {
		return SourceMetadata{}, err
	}

	meta, _ := raw["metadata"].(map[string]any)

	return SourceMetadata{
		RepoURL:   stringValue(meta, "github-repo"),
		Ref:       stringValue(meta, "github-ref"),
		TreeSHA:   stringValue(meta, "github-tree-sha"),
		Path:      stringValue(meta, "github-path"),
		Pinned:    stringValue(meta, "github-pinned"),
		RepoID:    repoID(meta["github-repo-id"]),
		LocalPath: stringValue(meta, "local-path"),
		Extra:     extraKeys(meta),
	}, nil
}

func extraKeys(meta map[string]any) map[string]any {
	var extra map[string]any

	for key, value := range meta {
		if strings.HasPrefix(key, "github-") && !slices.Contains(managedKeys, key) {
			if extra == nil {
				extra = map[string]any{}
			}

			extra[key] = value
		}
	}

	return extra
}

// InjectSourceMetadata は gh 互換のソースのメタデータを SKILL.md の内容にマージし、
// ほかのフロントマターのキーと本文は保つ。フロントマターがなければ作る
func InjectSourceMetadata(content string, m SourceMetadata) (string, error) {
	raw, body, err := parseFrontmatter(content)
	if err != nil {
		return "", err
	}

	if raw == nil {
		raw = make(map[string]any)
	}

	meta, _ := raw["metadata"].(map[string]any)
	if meta == nil {
		meta = make(map[string]any)
	}

	maps.DeleteFunc(meta, func(key string, _ any) bool { return isSourceKey(key) })
	maps.Copy(meta, m.keys())
	raw["metadata"] = meta

	return serializeFrontmatter(raw, body)
}

// managedKeys は skolar が読み書きするキーと、古い gh が書いた旧形式のキー (github-owner、github-sha) である
var managedKeys = []string{"github-repo", "github-ref", "github-tree-sha", "github-path", "github-pinned", "github-repo-id", "github-owner", "github-sha"}

func (m SourceMetadata) keys() map[string]any {
	switch {
	case m.IsGitHub():
		keys := maps.Clone(m.Extra)
		if keys == nil {
			keys = map[string]any{}
		}

		keys["github-repo"] = m.RepoURL
		keys["github-ref"] = m.Ref
		keys["github-tree-sha"] = m.TreeSHA

		keys["github-path"] = m.Path
		if m.RepoID != "" {
			keys["github-repo-id"] = m.RepoID
		}

		if m.Pinned != "" {
			keys["github-pinned"] = m.Pinned
		}

		return keys
	case m.IsLocal():
		return map[string]any{"local-path": m.LocalPath}
	}

	return nil
}

func isSourceKey(key string) bool {
	return strings.HasPrefix(key, "github-") || key == "local-path"
}

// repoID は gh と同じく文字列と整数の github-repo-id を読む
func repoID(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case int:
		return strconv.Itoa(v)
	}

	return ""
}

func stringValue(meta map[string]any, key string) string {
	value, _ := meta[key].(string)
	return value
}

// parseFrontmatter は SKILL.md の内容を YAML フロントマターの map と本文に分ける。
// フロントマターがなければ nil の map と全体を本文として返す。区切りの扱いは
// 注入後のファイルがバイト単位で互換になるよう、意図的に gh skill (cli/cli) に合わせている
func parseFrontmatter(content string) (map[string]any, string, error) {
	trimmed := strings.TrimLeft(content, "\r\n")
	if !strings.HasPrefix(trimmed, frontmatterDelimiter) {
		return nil, content, nil
	}

	rest := strings.TrimLeft(trimmed[len(frontmatterDelimiter):], "\r\n")

	before, after, ok := strings.Cut(rest, "\n"+frontmatterDelimiter)
	if !ok {
		return nil, content, nil
	}

	var raw map[string]any
	if err := yaml.Unmarshal([]byte(before), &raw); err != nil {
		return nil, "", fmt.Errorf("フロントマターの YAML が不正です: %w", err)
	}

	body := strings.TrimLeft(after, "\r\n")

	return raw, body, nil
}

func serializeFrontmatter(raw map[string]any, body string) (string, error) {
	yamlBytes, err := yaml.Marshal(raw)
	if err != nil {
		return "", fmt.Errorf("フロントマターのシリアライズ: %w", err)
	}

	var buf bytes.Buffer
	buf.WriteString(frontmatterDelimiter + "\n")
	buf.Write(yamlBytes)
	buf.WriteString(frontmatterDelimiter + "\n")

	if body != "" {
		buf.WriteString(body)

		if !strings.HasSuffix(body, "\n") {
			buf.WriteString("\n")
		}
	}

	return buf.String(), nil
}
