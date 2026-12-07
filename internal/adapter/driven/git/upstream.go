package git

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sync"
	"testing/fstest"

	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/port"
)

// Flavor はどのツールと同じ方法でソースを読むかを表す
type Flavor int

const (
	// Vercel は vercel-labs/skills と同じく ref の先端を git checkout が書き出すとおりに読み、
	// モードを保ってリンクをリンク先の内容にし、除外対象のファイルを含めない
	Vercel Flavor = iota
	// GH は gh skill と同じく最新リリースのツリーを保存されたまま読み、ファイルをすべて 0644 にして
	// リンクをリンク先のパスを内容とするファイルにする
	GH
)

// Upstream はキャッシュを通してソースリポジトリを読む
type Upstream struct {
	cache  *Cache
	flavor Flavor
}

var _ port.Upstream = (*Upstream)(nil)

// NewUpstream は c を通して flavor の方法でソースを読む Upstream を返す
func NewUpstream(c *Cache, flavor Flavor) *Upstream {
	return &Upstream{cache: c, flavor: flavor}
}

// Latest は add の引数の形式のソース repo の最新の内容を返す
func (u *Upstream) Latest(ctx context.Context, repo string) (domain.Snapshot, error) {
	ref, err := domain.ParseSource(repo)
	if err != nil {
		return domain.Snapshot{}, err
	}

	if u.flavor == Vercel {
		resolved, err := ResolveDefault(ctx, ref.CloneURL, ref.Ref)
		if err != nil {
			return domain.Snapshot{}, err
		}

		snap, err := u.cache.Checkout(ctx, ref.CloneURL, resolved)
		if err != nil {
			return domain.Snapshot{}, err
		}

		return domain.Snapshot{
			Ref: snap.Ref.Full, Commit: snap.Commit, FS: snap.FS, Content: u.content(snap.FS),
			ID: func() (string, error) { return "", nil },
		}, nil
	}

	if ref.SourceType != domain.SourceGitHub {
		return domain.Snapshot{}, fmt.Errorf("%s は GitHub のリポジトリではありません", repo)
	}

	resolved, err := ResolveLatest(ctx, ref.CanonicalSource, ref.CloneURL, ref.Ref)
	if err != nil {
		return domain.Snapshot{}, err
	}

	snap, err := u.cache.Fetch(ctx, ref.CloneURL, resolved)
	if err != nil {
		return domain.Snapshot{}, err
	}

	return domain.Snapshot{
		Ref: snap.Ref.Full, Commit: snap.Commit, FS: snap.FS, Content: u.content(snap.FS), TreeSHA: snap.TreeSHA,
		ID:     sync.OnceValues(func() (string, error) { return repositoryID(ctx, ref.CanonicalSource) }),
		Direct: true,
	}, nil
}

// Tree はキャッシュにないツリーを repo からまとめて取得し、その内容を返す
func (u *Upstream) Tree(ctx context.Context, repo string, revs ...string) (map[string]fs.FS, map[string]error) {
	trees, errs := map[string]fs.FS{}, map[string]error{}

	ref, err := domain.ParseSource(repo)
	if err != nil {
		for _, rev := range revs {
			errs[rev] = err
		}

		return trees, errs
	}

	fetchErrs := u.cache.FetchTrees(ctx, ref.CloneURL, revs)

	for _, rev := range revs {
		if err := fetchErrs[rev]; err != nil {
			errs[rev] = err
			continue
		}

		tree, err := u.cache.ReadTree(ctx, ref.CloneURL, rev)
		if err == nil {
			tree, err = u.content(tree)(".")
		}

		if err != nil {
			errs[rev] = err
			continue
		}

		trees[rev] = tree
	}

	return trees, errs
}

func (u *Upstream) content(repo fs.FS) func(dir string) (fs.FS, error) {
	return func(dir string) (fs.FS, error) {
		sub, err := domain.Sub(repo, dir)
		if err != nil {
			return nil, err
		}

		var files []domain.File
		if u.flavor == Vercel {
			files, err = domain.VercelFiles(sub)
		} else {
			files, err = ghFiles(sub)
		}

		if err != nil {
			return nil, err
		}

		m := fstest.MapFS{}
		for _, f := range files {
			m[f.Path] = &fstest.MapFile{Data: f.Data, Mode: f.Mode}
		}

		return m, nil
	}
}

func ghFiles(src fs.FS) ([]domain.File, error) {
	info, err := fs.Stat(src, ".")
	if err != nil {
		return nil, err
	}

	if !info.IsDir() {
		return nil, errors.New("スキルがディレクトリではありません")
	}

	var files []domain.File

	err = fs.WalkDir(src, ".", func(rel string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case !filepath.IsLocal(filepath.FromSlash(rel)):
			return fmt.Errorf("%q はローカルのパスではありません", rel)
		case d.IsDir() && d.Name() == ".git":
			return fs.SkipDir
		case d.Type().IsRegular():
			data, err := fs.ReadFile(src, rel)
			files = append(files, domain.File{Path: rel, Mode: 0o644, Data: data})

			return err
		case d.Type()&fs.ModeSymlink != 0:
			target, err := fs.ReadLink(src, rel)
			files = append(files, domain.File{Path: rel, Mode: 0o644, Data: []byte(target)})

			return err
		}

		return nil
	})

	return files, err
}
