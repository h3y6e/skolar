package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/h3y6e/skolar/internal/domain"
)

type trees struct {
	fs   map[string]fs.FS
	errs map[string]error
}

// Verify はインストール済みのスキルを記録と比べる。記録のないスキルのディレクトリも検証できないものとして報告する
func (s *Service) Verify(ctx context.Context, skills []string) ([]domain.VerifyResult, error) {
	all, err := s.load(ctx)
	if err != nil {
		return nil, err
	}

	unrecorded, err := s.unrecorded(all)
	if err != nil {
		return nil, err
	}

	if len(skills) > 0 {
		all = slices.DeleteFunc(all, func(r owned) bool { return !domain.Selected(skills, r.Name, r.Upstream) })
		unrecorded = slices.DeleteFunc(unrecorded, func(r domain.VerifyResult) bool { return !domain.Selected(skills, r.SkillName) })
	}

	src := &recordedSource{s: s, revs: map[sourceKey][]string{}}

	for _, r := range all {
		if r.Integrity != nil && r.Invalid == "" && r.Integrity.Rev() != "" {
			key := sourceKey{r.store, r.Source.Input()}
			src.revs[key] = append(src.revs[key], r.Integrity.Rev())
		}
	}

	results := parallelMap(all, func(r owned) domain.VerifyResult { return s.verify(ctx, r, src) })
	results = append(results, unrecorded...)
	slices.SortFunc(results, func(a, b domain.VerifyResult) int { return cmp.Compare(a.SkillName, b.SkillName) })

	return results, nil
}

func (s *Service) verify(ctx context.Context, r owned, src *recordedSource) domain.VerifyResult {
	result := domain.VerifyResult{SkillName: r.Name, Source: r.Source.Repo}
	if result.ManagedBy = s.stores[r.store].manager(); result.ManagedBy == "" && r.Upstream == r.Name {
		result.Reinstall = r.Source.Input()
	}

	switch {
	case r.Integrity == nil:
		result.Status, result.Reason = domain.VerifyLocal, r.Source.Repo
	case r.Invalid != "":
		result.Status, result.Reason = domain.VerifyUnverifiable, r.Invalid
	default:
		installed, err := s.ws.Read(r.Name)
		if err != nil {
			result.Status, result.Reason = domain.VerifyUnverifiable, err.Error()
			break
		}

		v := r.Integrity.Verify(installed, func() (fs.FS, error) { return src.content(ctx, r) })
		result.Status, result.Files, result.Reason = v.Status, v.Files, v.Reason
	}

	return result
}

// recordedSource は記録した上流の内容を取得する。リビジョンを記録する形式はソースごとにまとめて取得し、
// それ以外は最新の内容から記録したスキルを探す
type recordedSource struct {
	s         *Service
	revs      map[sourceKey][]string
	fetched   onceMap[sourceKey, trees]
	snapshots onceMap[sourceKey, located]
}

func (src *recordedSource) content(ctx context.Context, r owned) (fs.FS, error) {
	key := sourceKey{r.store, r.Source.Input()}

	if rev := r.Integrity.Rev(); rev != "" {
		t, _ := src.fetched.do(key, func() (trees, error) {
			fsys, errs := src.s.stores[r.store].upstream.Tree(ctx, key.input, src.revs[key]...)
			return trees{fsys, errs}, nil
		})
		if err := t.errs[rev]; err != nil {
			return nil, err
		}

		return t.fs[rev], nil
	}

	l, err := src.snapshots.do(key, func() (located, error) {
		snap, upstream, err := src.s.fetch(ctx, key)
		return located{snap, upstream}, err
	})
	if err != nil {
		return nil, err
	}

	up, err := domain.Locate(r.Record, l.snap, l.upstream)
	if err != nil {
		return nil, err
	}

	return l.snap.Content(up.Path)
}

type located struct {
	snap     domain.Snapshot
	upstream []domain.DiscoveredSkill
}

func (s *Service) unrecorded(all []owned) ([]domain.VerifyResult, error) {
	root, err := s.ws.Read(".")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	entries, err := fs.ReadDir(root, ".")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("スキルのディレクトリの読み取り: %w", err)
	}

	var results []domain.VerifyResult

	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || slices.ContainsFunc(all, func(r owned) bool { return r.Name == e.Name() }) {
			continue
		}

		reason := "ロックファイルのエントリも gh skill のメタデータもありません"
		if data, err := fs.ReadFile(root, e.Name()+"/SKILL.md"); err != nil {
			reason = err.Error()
		} else if _, err := domain.ParseSourceMetadata(string(data)); err != nil {
			reason = err.Error()
		}

		results = append(results, domain.VerifyResult{SkillName: e.Name(), Status: domain.VerifyUnverifiable, Reason: reason})
	}

	return results, nil
}
