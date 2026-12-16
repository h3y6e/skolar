package skillslock

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/port"
)

// Store はスキルディレクトリのスキルを skills-lock.json に記録する
type Store struct {
	layout Layout
}

var _ port.RecordWriter = (*Store)(nil)

// NewStore はスキルディレクトリ dir の記録を返す
func NewStore(dir string) *Store {
	return &Store{layout: NewLayout(dir)}
}

// Load はロックファイルのスキルを返す。v1 のロックファイルは v2 に移行した内容を返し、書き込みはしない
func (s *Store) Load(context.Context) ([]domain.Record, error) {
	f, err := s.layout.ReadLockFile()
	if err != nil {
		return nil, err
	}

	migrate(s.layout, &f)

	var rs []domain.Record

	for name, e := range s.layout.Entries(f) {
		dir := ""
		if e.SkillPath != "" {
			dir = path.Dir(e.SkillPath)
		}

		rs = append(rs, domain.Record{
			Name:      name,
			Upstream:  e.UpstreamName(name),
			Source:    domain.Source{Type: e.SourceType, Repo: e.Source, Ref: e.Ref, Commit: e.Commit, Path: dir},
			Integrity: domain.ContentHash(e.ComputedHash),
			Extra:     e.Extra,
		})
	}

	return rs, nil
}

// Accepts は、ロックファイルがあるかソースが GitHub でないときにスキルを受け付ける。
// ロックファイルがなく GitHub のソースなら gh skill 形式に譲る
func (s *Store) Accepts(src domain.Source) error {
	if !s.layout.UsesLockfile() {
		return fmt.Errorf("%s のソースは %q に追加できません: skills-lock.json に記録できるのは %s のみです", src.Type, s.layout.Dir, DefaultDir)
	}

	_, err := ReadFile(s.layout.LockPath())
	switch {
	case err == nil:
		return nil
	case !errors.Is(err, os.ErrNotExist):
		return err
	case src.Type == SourceGitHub:
		return errors.New("ロックファイルがないので GitHub のソースは gh skill 形式で記録します")
	}

	return nil
}

// Sum は dir のスキルの computedHash を計算する
func (s *Store) Sum(snap domain.Snapshot, dir string) (domain.Integrity, error) {
	return domain.ContentHash("").Sum(snap, dir)
}

// Put は記録をロックファイルのエントリとして書き込む
func (s *Store) Put(_ context.Context, rs []domain.Record) error {
	return s.update(func(f *File) {
		for _, r := range rs {
			f.Skills[r.Name] = entry(r)
		}
	})
}

// Delete は names のエントリをロックファイルから削除する
func (s *Store) Delete(_ context.Context, names []string) error {
	return s.update(func(f *File) {
		for _, name := range names {
			delete(f.Skills, name)
		}
	})
}

func (s *Store) update(fn func(*File)) error {
	if err := Update(s.layout.LockPath(), func(f *File) error {
		migrate(s.layout, f)
		fn(f)

		return nil
	}); err != nil {
		return fmt.Errorf("ロックファイルの書き込み: %w", err)
	}

	return nil
}

func entry(r domain.Record) Entry {
	e := Entry{
		Source:       r.Source.Repo,
		Ref:          r.Source.Ref,
		SourceType:   r.Source.Type,
		ComputedHash: r.Integrity.String(),
		Extra:        r.Extra,
	}

	if r.Source.Path != "" {
		e.SkillPath = path.Join(r.Source.Path, "SKILL.md")
	}

	if r.Upstream != r.Name {
		e.SkillName = r.Upstream
	}

	// vercel-labs/skills と同じく git から取得したソースにだけコミットを記録する
	if r.Source.Type != SourceLocal {
		e.Commit = r.Source.Commit
	}

	return e
}

// legacyHash はロックファイル v1 の computedHash を返す。通常ファイルのパスと内容を
// locale 順に並べた SHA-256 で、.git と node_modules は除く。v1 の移行で照合にだけ使う
func legacyHash(fsys fs.FS) (string, error) {
	var files []string

	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() && p != "." && (d.Name() == ".git" || d.Name() == "node_modules") {
			return fs.SkipDir
		}

		if d.Type().IsRegular() {
			files = append(files, p)
		}

		return nil
	})
	if err != nil {
		return "", fmt.Errorf("ハッシュの計算: %w", err)
	}

	slices.SortFunc(files, collate.New(language.Und).CompareString)

	h := sha256.New()

	for _, p := range files {
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return "", fmt.Errorf("ハッシュの計算: %w", err)
		}

		_, _ = io.WriteString(h, p)
		_, _ = h.Write(data)
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

// migrate は vercel-labs/skills v1.10.0 と同じく v1 のロックファイルを v2 にする。computedHash は
// インストール済みのスキルが v1 のハッシュと一致するときだけ v2 で計算し直し、それ以外は空にする。
// 手で変えられたファイルを信用しないためである
func migrate(layout Layout, f *File) {
	if f.Version != 1 {
		return
	}

	for name, e := range f.Skills {
		dir := os.DirFS(layout.SkillDir(name))

		v1, err := legacyHash(dir)
		if err != nil || e.ComputedHash == "" || v1 != e.ComputedHash {
			e.ComputedHash = ""
		} else if e.ComputedHash, err = domain.ComputeHash(dir); err != nil {
			e.ComputedHash = ""
		}

		f.Skills[name] = e
	}

	f.Version = Version
}
