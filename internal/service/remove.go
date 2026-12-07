package service

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/port"
)

// Remove はパターンに一致するインストール済みのスキルとその記録を削除する
func (s *Service) Remove(ctx context.Context, req port.RemoveRequest) error {
	all, err := s.load(ctx)
	if err != nil {
		return err
	}

	var names []string

	for _, p := range req.Patterns {
		n := len(names)

		for _, r := range all {
			if domain.Selected([]string{p}, r.Name) {
				names = append(names, r.Name)
			}
		}

		if len(names) == n {
			return &port.SkillNotFoundError{Pattern: p}
		}
	}

	slices.Sort(names)
	names = slices.Compact(names)

	if ok, err := req.Confirm(names); !ok || err != nil {
		return err
	}

	byStore := map[int][]string{}

	for _, name := range names {
		if err := s.ws.Remove(name); err != nil {
			return fmt.Errorf("スキルディレクトリ %q の削除: %w", name, err)
		}

		i := slices.IndexFunc(all, func(r owned) bool { return r.Name == name })
		byStore[all[i].store] = append(byStore[all[i].store], name)
	}

	for _, i := range slices.Sorted(maps.Keys(byStore)) {
		w, ok := s.stores[i].Records.(port.RecordWriter)
		if !ok {
			return fmt.Errorf("読み取り専用の記録は削除できません: %v", byStore[i])
		}

		if err := w.Delete(ctx, byStore[i]); err != nil {
			return err
		}
	}

	return nil
}
