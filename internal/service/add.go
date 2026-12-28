package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/port"
)

// Add はソースのスキルをインストールし、受け付ける最初の形式で記録する
func (s *Service) Add(ctx context.Context, req port.AddRequest) error {
	ref, err := domain.ParseSource(req.Source)
	if err != nil {
		return err
	}

	all, err := s.load(ctx)
	if err != nil {
		return err
	}

	src := domain.Source{Type: ref.SourceType, Repo: ref.CanonicalSource, Ref: ref.Ref}
	if ref.SourceType == domain.SourceLocal {
		src.Repo = ref.CloneURL
	}

	i, w, err := s.writer(src)
	if err != nil {
		return err
	}

	req.Status("取得中: " + ref.CanonicalSource)
	snap, err := s.stores[i].upstream.Latest(ctx, ref.Raw)

	req.Status("")

	if err != nil {
		return fmt.Errorf("%s の取得: %w", ref.CanonicalSource, err)
	}

	discovered, err := discover(snap, req.Skills)
	if err != nil {
		return err
	}

	names := make([]string, len(discovered))
	for j, d := range discovered {
		names[j] = d.Name
	}

	if err := s.managed(all, names); err != nil {
		return err
	}

	plan := make([]port.Install, len(discovered))
	for j, d := range discovered {
		plan[j] = port.Install{Name: d.Name, Overwrite: s.exists(d.Name)}
	}

	if ok, err := req.Confirm(plan); !ok || err != nil {
		return err
	}

	srcs, records, err := newRecords(w, snap, src, discovered)
	if err != nil {
		return err
	}

	return s.install(ctx, srcs, map[int][]domain.Record{i: records})
}

func newRecords(w port.RecordWriter, snap domain.Snapshot, src domain.Source, discovered []domain.DiscoveredSkill) (map[string]fs.FS, []domain.Record, error) {
	id, err := snap.ID()
	if err != nil {
		return nil, nil, fmt.Errorf("%s のリポジトリ ID の取得: %w", src.Repo, err)
	}

	src.ID = id
	srcs := map[string]fs.FS{}
	records := make([]domain.Record, len(discovered))

	for j, d := range discovered {
		content, err := snap.Content(d.Path)
		if err != nil {
			return nil, nil, fmt.Errorf("%q の読み取り: %w", d.Name, err)
		}

		integrity, err := w.Sum(snap, d.Path)
		if err != nil {
			return nil, nil, fmt.Errorf("%q のハッシュの計算: %w", d.Name, err)
		}

		srcs[d.Name] = content
		r := domain.Record{Name: d.Name, Upstream: d.Name, Source: src, Integrity: integrity}
		r.Source.Resolved, r.Source.Commit, r.Source.Path = snap.Ref, snap.Commit, d.Path
		records[j] = r
	}

	return srcs, records, nil
}

func discover(snap domain.Snapshot, skills []string) ([]domain.DiscoveredSkill, error) {
	discovered, err := domain.DiscoverSkills(snap.FS)
	if err != nil {
		return nil, fmt.Errorf("スキルの探索: %w", err)
	}

	discovered = domain.FilterDiscoveredSkills(discovered, skills)
	if len(discovered) == 0 {
		return nil, errors.New("インストールするスキルが見つかりません")
	}

	return discovered, nil
}
