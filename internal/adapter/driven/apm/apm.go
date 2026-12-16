// Package apm は microsoft/apm が書く apm.lock.yaml からスキルディレクトリのスキルの記録を読む。書き込みはしない
package apm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/port"
)

var scpURL = regexp.MustCompile(`^[^/@:]+@[^/:]+:`)

// FileName は apm のロックファイル名である
const FileName = "apm.lock.yaml"

// Reader はスキルディレクトリに apm が配置したスキルの記録を読む
type Reader struct {
	root string
	dir  string
}

var _ port.ManagedReader = (*Reader)(nil)

// NewReader はスキルディレクトリ dir の記録を返す。ロックファイルは dir が絶対パスなら
// 二階層上、相対パスなら作業ディレクトリにあるものとする
func NewReader(dir string) *Reader {
	dir = filepath.Clean(dir)

	root := "."
	if filepath.IsAbs(dir) {
		root = filepath.Dir(filepath.Dir(dir))
	}

	return &Reader{root: root, dir: dir}
}

// ManagedBy は apm を返す。skolar は apm が配置したスキルを変更しない
func (r *Reader) ManagedBy() string { return "apm" }

type lockFile struct {
	Version                 string            `yaml:"lockfile_version"`
	Dependencies            []dependency      `yaml:"dependencies"`
	LocalDeployedFiles      []string          `yaml:"local_deployed_files"`
	LocalDeployedFileHashes map[string]string `yaml:"local_deployed_file_hashes"`
}

type dependency struct {
	RepoURL            string            `yaml:"repo_url"`
	Host               string            `yaml:"host"`
	Source             string            `yaml:"source"`
	LocalPath          string            `yaml:"local_path"`
	ResolvedRef        string            `yaml:"resolved_ref"`
	ResolvedCommit     string            `yaml:"resolved_commit"`
	VirtualPath        string            `yaml:"virtual_path"`
	DeployedFiles      []string          `yaml:"deployed_files"`
	DeployedFileHashes map[string]string `yaml:"deployed_file_hashes"`
}

// Load は deployed_files のうちスキルディレクトリの下にあるものをスキルごとにまとめて返す。
// apm は 1 つのパッケージを複数のターゲットのディレクトリに配置するので、ほかのディレクトリのファイルは無視する
func (r *Reader) Load(context.Context) ([]domain.Record, error) {
	lockPath := filepath.Join(r.root, FileName)

	data, err := os.ReadFile(lockPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("%s の読み取り: %w", lockPath, err)
	}

	var f lockFile
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%s のデコード: %w", lockPath, err)
	}

	if !slices.Contains([]string{"1", "2", "3", "4"}, f.Version) {
		return nil, fmt.Errorf("%s の lockfile_version %q には対応していません (4 まで)", lockPath, f.Version)
	}

	prefix, err := r.prefix()
	if err != nil {
		return nil, err
	}

	var rs []domain.Record

	add := func(src domain.Source, pinned bool, files []string, hashes map[string]string) {
		for name, h := range skills(prefix, files, hashes) {
			if slices.ContainsFunc(rs, func(r domain.Record) bool { return r.Name == name }) {
				continue
			}

			r := domain.Record{Name: name, Upstream: name, Source: src, Pinned: pinned, Integrity: h}
			r.Source.Path = skillPath(name, src)

			if len(h) == 0 {
				r.Invalid = "apm.lock.yaml にファイルのハッシュが記録されていません"
			}

			rs = append(rs, r)
		}
	}

	for _, d := range f.Dependencies {
		add(r.source(d), false, d.DeployedFiles, d.DeployedFileHashes)
	}

	add(domain.Source{Type: domain.SourceLocal, Repo: r.root}, true, f.LocalDeployedFiles, f.LocalDeployedFileHashes)

	return rs, nil
}

// prefix はロックファイルのあるディレクトリからスキルディレクトリへのスラッシュ区切りの相対パスを返す
func (r *Reader) prefix() (string, error) {
	root, err := filepath.Abs(r.root)
	if err != nil {
		return "", err
	}

	dir, err := filepath.Abs(r.dir)
	if err != nil {
		return "", err
	}

	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return "", err
	}

	return filepath.ToSlash(rel) + "/", nil
}

// skills は prefix の下に配置されたファイルのハッシュをスキルの名前ごとにまとめる。
// ディレクトリのエントリにはハッシュがない
func skills(prefix string, files []string, hashes map[string]string) map[string]domain.FileHashes {
	out := map[string]domain.FileHashes{}

	for _, f := range files {
		rest, ok := strings.CutPrefix(strings.TrimSuffix(f, "/"), prefix)
		name, file, nested := strings.Cut(rest, "/")

		if !ok || !nested || file == "" || name == "." || name == ".." {
			continue
		}

		if out[name] == nil {
			out[name] = domain.FileHashes{}
		}

		if h, ok := hashes[f]; ok {
			out[name][file] = h
		}
	}

	return out
}

// skillPath はスキル name の上流のディレクトリを返す。apm はパッケージ (virtual_path があればその
// ディレクトリ) の直下の SKILL.md をパッケージの名前のスキルとして配置する。それ以外のスキルは
// 上流で名前から探すので空を返す
func skillPath(name string, src domain.Source) string {
	if src.Path != "" {
		if path.Base(src.Path) == name {
			return src.Path
		}

		return ""
	}

	if path.Base(src.Repo) == name {
		return "."
	}

	return ""
}

func (r *Reader) source(d dependency) domain.Source {
	src := domain.Source{Ref: d.ResolvedRef, Commit: d.ResolvedCommit, Path: d.VirtualPath}

	repo := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(d.RepoURL, "https://"), "http://"), ".git")
	host := cmp.Or(d.Host, "github.com")

	switch {
	case d.Source == "local":
		src.Type, src.Repo = domain.SourceLocal, filepath.Join(r.root, filepath.FromSlash(cmp.Or(d.LocalPath, d.RepoURL)))
	case strings.Contains(d.RepoURL, "://") && !strings.HasPrefix(d.RepoURL, "https://"), scpURL.MatchString(d.RepoURL):
		src.Type, src.Repo = domain.SourceGit, d.RepoURL
	case host == "github.com":
		src.Type, src.Repo = domain.SourceGitHub, strings.TrimPrefix(repo, "github.com/")
	case host == "gitlab.com":
		src.Type, src.Repo = domain.SourceGitLab, strings.TrimPrefix(repo, "gitlab.com/")
	default:
		src.Type, src.Repo = domain.SourceGit, "https://"+path.Join(host, strings.TrimPrefix(repo, host+"/"))
	}

	return src
}
