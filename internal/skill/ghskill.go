// Package skill はスキルディレクトリのファイルと、gh skill が SKILL.md のフロントマターに書く記録を読み書きする
package skill

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/port"
)

// InstalledSkill はインストール先のディレクトリにあるスキルで、その SKILL.md の
// フロントマターに gh 互換のソースのメタデータがあるものである
type InstalledSkill struct {
	Name string
	// UpstreamName はソースでのスキル名で、ディレクトリ名 Name と異なることがある
	UpstreamName string
	Dir          string
	Meta         domain.SourceMetadata
}

// ScanInstalledSkills は skillsDir のスキルのうち gh 互換のソースのメタデータを持つものを
// 名前順に返す。メタデータのないスキル、SKILL.md を読めないスキル、
// フロントマターが不正なスキルはスキップする
func ScanInstalledSkills(skillsDir string) ([]InstalledSkill, error) {
	entries, err := os.ReadDir(skillsDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("スキルのディレクトリ %q の読み取り: %w", skillsDir, err)
	}

	var installed []InstalledSkill

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		dir := filepath.Join(skillsDir, entry.Name())

		data, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
		if err != nil {
			continue
		}

		meta, err := domain.ParseSourceMetadata(string(data))
		if err != nil || (!meta.IsGitHub() && !meta.IsLocal()) {
			continue
		}

		installed = append(installed, InstalledSkill{
			Name:         entry.Name(),
			UpstreamName: cmp.Or(domain.SkillName(data, cmp.Or(meta.Path, ".")), entry.Name()),
			Dir:          dir,
			Meta:         meta,
		})
	}

	slices.SortFunc(installed, func(a, b InstalledSkill) int {
		return cmp.Compare(a.Name, b.Name)
	})

	return installed, nil
}

// GHStore は gh skill と同じく、スキルディレクトリのスキルの出どころを各 SKILL.md の
// フロントマターに記録する
type GHStore struct {
	dir string
}

var _ port.RecordWriter = (*GHStore)(nil)

// NewGHStore はスキルディレクトリ dir の記録を返す
func NewGHStore(dir string) *GHStore {
	return &GHStore{dir: filepath.Clean(dir)}
}

// Load は gh 互換のソースのメタデータを持つスキルを返す
func (s *GHStore) Load(context.Context) ([]domain.Record, error) {
	installed, err := ScanInstalledSkills(s.dir)
	if err != nil {
		return nil, err
	}

	rs := make([]domain.Record, len(installed))
	for i, sk := range installed {
		rs[i] = record(sk)
	}

	return rs, nil
}

func record(s InstalledSkill) domain.Record {
	r := domain.Record{Name: s.Name, Upstream: s.UpstreamName}

	if s.Meta.IsLocal() {
		r.Source = domain.Source{Type: domain.SourceLocal, Repo: s.Meta.LocalPath}
		return r
	}

	repo, err := domain.OwnerRepoFromURL(s.Meta.RepoURL)
	if err != nil {
		repo = s.Meta.RepoURL
	}

	r.Source = domain.Source{
		Type: domain.SourceGitHub, Repo: repo, Ref: s.Meta.Pinned, Resolved: s.Meta.Ref, Path: s.Meta.Path, ID: s.Meta.RepoID,
	}
	r.Pinned = s.Meta.Pinned != ""
	r.Integrity = domain.TreeSHA(s.Meta.TreeSHA)
	r.Extra = s.Meta.Extra

	if s.Meta.Path == "" {
		r.Invalid = "スキルのメタデータに github-path がありません"
	}

	return r
}

// Accepts は GitHub のソースだけを受け付ける
func (s *GHStore) Accepts(src domain.Source) error {
	if src.Type != domain.SourceGitHub {
		return fmt.Errorf("gh skill 形式が対応するのは github のソースだけです (%q)", src.Type)
	}

	return nil
}

// Sum は dir の git ツリー SHA を返す
func (s *GHStore) Sum(snap domain.Snapshot, dir string) (domain.Integrity, error) {
	return domain.TreeSHA("").Sum(snap, dir)
}

// Put は各スキルの SKILL.md に記録をソースのメタデータとして注入する。明示した ref は固定として記録する
func (s *GHStore) Put(_ context.Context, rs []domain.Record) error {
	for _, r := range rs {
		meta := domain.SourceMetadata{
			RepoURL: domain.RepoURLForSource(r.Source.Repo),
			Ref:     r.Source.Resolved,
			TreeSHA: r.Integrity.String(),
			Path:    r.Source.Path,
			Pinned:  r.Source.Ref,
			RepoID:  r.Source.ID,
			Extra:   r.Extra,
		}
		if err := s.rewrite(r.Name, meta); err != nil {
			return fmt.Errorf("%q のメタデータの注入: %w", r.Name, err)
		}
	}

	return nil
}

// Delete は残っているスキルの SKILL.md からソースのメタデータを取り除く
func (s *GHStore) Delete(_ context.Context, names []string) error {
	for _, name := range names {
		err := s.rewrite(name, domain.SourceMetadata{})
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%q のメタデータの削除: %w", name, err)
		}
	}

	return nil
}

func (s *GHStore) rewrite(name string, meta domain.SourceMetadata) error {
	path := filepath.Join(s.dir, name, "SKILL.md")

	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	injected, err := domain.InjectSourceMetadata(string(data), meta)
	if err != nil {
		return err
	}

	return os.WriteFile(path, []byte(injected), 0o644)
}
