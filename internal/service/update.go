package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"sync"

	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/port"
)

type sourceKey struct {
	store int
	input string
}

// PlanUpdate はインストール済みのスキルを上流と比べ、更新候補とその変更量を返す。
// ソースは並列に取得し、取得に失敗したソースはそのソースのスキルだけを失敗させる
func (s *Service) PlanUpdate(ctx context.Context, req port.UpdateRequest) (port.UpdatePlan, error) {
	all, err := s.load(ctx)
	if err != nil {
		return port.UpdatePlan{}, err
	}

	selected, err := filterBySource(all, req.Source)
	if err != nil {
		return port.UpdatePlan{}, err
	}

	selected = slices.DeleteFunc(selected, func(r owned) bool {
		return len(req.Skills) > 0 && !domain.Selected(req.Skills, r.Name, r.Upstream)
	})
	if len(selected) == 0 {
		return port.UpdatePlan{}, nil
	}

	plan := port.UpdatePlan{Installed: true}
	groups := map[sourceKey][]owned{}

	var keys []sourceKey

	for _, r := range selected {
		switch {
		case !r.Source.Type.Supported():
			plan.Skipped = append(plan.Skipped, domain.SkippedEntry{SkillName: r.Name, SourceType: r.Source.Type})
		case r.Pinned:
			plan.Candidates = append(plan.Candidates, domain.UpdateCandidate{
				SkillName: r.Name, UpstreamName: r.Upstream, Source: r.Source.Repo, Ref: r.Source.Resolved,
				Status: domain.StatusPinned, Path: r.Source.Path, Reason: r.Source.Ref,
			})
		case r.Integrity == nil:
			plan.Candidates = append(plan.Candidates, domain.UpdateCandidate{
				SkillName: r.Name, UpstreamName: r.Upstream, Status: domain.StatusLocal, Reason: r.Source.Repo,
			})
		case r.Invalid != "":
			plan.Candidates = append(plan.Candidates, s.failed(r, r.Invalid))
		default:
			key := sourceKey{r.store, r.Source.Input()}
			if _, ok := groups[key]; !ok {
				keys = append(keys, key)
			}

			groups[key] = append(groups[key], r)
		}
	}

	var (
		mu sync.Mutex
		n  int
	)

	parallelMap(keys, func(key sourceKey) struct{} {
		cs := s.resolveGroup(ctx, key, groups[key])

		mu.Lock()
		defer mu.Unlock()

		plan.Candidates = append(plan.Candidates, cs...)
		n++
		req.Progress(n, len(keys))

		return struct{}{}
	})

	domain.SortCandidates(plan.Candidates)
	plan.Candidates = slices.DeleteFunc(domain.FilterCandidates(dropInstalledNews(plan.Candidates), req.Skills), func(c domain.UpdateCandidate) bool {
		return c.Status == domain.StatusNew && s.exists(c.SkillName)
	})
	plan.Diffs = s.diffs(selected, plan.Candidates)

	return plan, nil
}

func filterBySource(all []owned, source string) ([]owned, error) {
	if source == "" {
		return all, nil
	}

	ref, err := domain.ParseSource(source)
	if err != nil {
		return nil, err
	}

	return slices.DeleteFunc(slices.Clone(all), func(r owned) bool {
		if r.Source.Repo != ref.CanonicalSource {
			return true
		}

		return r.Source.Ref != ref.Ref && (ref.Ref != "" || r.Pinned)
	}), nil
}

func (s *Service) diffs(selected []owned, candidates []domain.UpdateCandidate) map[int]domain.Stat {
	diffs := map[int]domain.Stat{}

	for i, c := range candidates {
		if !c.Applicable() {
			continue
		}

		j := slices.IndexFunc(selected, func(r owned) bool { return r.Name == c.SkillName })

		stat, err := s.diff(selected[j].Integrity, c)
		if err != nil {
			candidates[i].Status, candidates[i].Reason = domain.StatusCheckFailed, fmt.Sprintf("変更の集計: %v", err)
			continue
		}

		diffs[i] = stat
	}

	return diffs
}

func (s *Service) diff(integrity domain.Integrity, c domain.UpdateCandidate) (domain.Stat, error) {
	installed, err := s.ws.Read(c.SkillName)
	if err != nil {
		return domain.Stat{}, err
	}

	want, err := integrity.Normalize(installed, c.Content)
	if err != nil {
		return domain.Stat{}, err
	}

	return domain.DiffStat(want, installed)
}

func (s *Service) candidate(r owned) domain.UpdateCandidate {
	c := domain.UpdateCandidate{
		SkillName: r.Name, UpstreamName: r.Upstream, Source: r.Source.Repo, CurrentHash: r.Integrity.String(), Record: r.Record,
	}

	c.Manager = s.stores[r.store].manager()
	if r.Source.Resolved == "" {
		c.Ref = r.Source.Ref
	}

	return c
}

func (s *Service) failed(r owned, reason string) domain.UpdateCandidate {
	c := s.candidate(r)
	c.Status, c.Reason = domain.StatusCheckFailed, reason

	return c
}

func (s *Service) fetch(ctx context.Context, key sourceKey) (domain.Snapshot, []domain.DiscoveredSkill, error) {
	snap, err := s.stores[key.store].upstream.Latest(ctx, key.input)
	if err != nil {
		return domain.Snapshot{}, nil, fmt.Errorf("%s の取得: %w", key.input, err)
	}

	upstream, err := domain.DiscoverSkills(snap.FS)
	if err != nil {
		return domain.Snapshot{}, nil, fmt.Errorf("%s のスキルの探索: %w", key.input, err)
	}

	return snap, upstream, nil
}

func (s *Service) resolveGroup(ctx context.Context, key sourceKey, group []owned) []domain.UpdateCandidate {
	candidates := make([]domain.UpdateCandidate, 0, len(group))

	snap, upstream, err := s.fetch(ctx, key)
	if err != nil {
		for _, r := range group {
			candidates = append(candidates, s.failed(r, err.Error()))
		}

		return candidates
	}

	refused := false

	for _, r := range group {
		c := s.candidate(r)
		if r.Source.Resolved != "" {
			c.Ref = snap.Ref
		}

		if reason := checkID(r, snap); reason != "" {
			c.Status, c.Reason = domain.StatusCheckFailed, reason
			candidates = append(candidates, c)
			refused = true

			continue
		}

		candidates = append(candidates, resolve(c, r, snap, upstream))
	}

	domain.SortCandidates(candidates)

	if refused || s.stores[key.store].manager() != "" {
		return candidates
	}

	return append(candidates, newCandidates(candidates, upstream, key.input)...)
}

// checkID は gh skill update と同じく、インストール時のリポジトリ ID が記録されたスキルを
// 同じ名前の別のリポジトリから更新しないよう、更新できない理由を返す。
// リポジトリは名前の変更などで owner/name を別のリポジトリに譲ることがある
func checkID(r owned, snap domain.Snapshot) string {
	if r.Source.ID == "" {
		return ""
	}

	id, err := snap.ID()
	switch {
	case err != nil:
		return fmt.Sprintf("%s がインストールしたリポジトリか確かめられません: %v", r.Source.Repo, err)
	case id != r.Source.ID:
		return fmt.Sprintf("%s はインストールしたリポジトリではありません (github-repo-id %s、現在は %s)。新しいリポジトリを使うには skolar add で入れ直してください", r.Source.Repo, r.Source.ID, id)
	}

	return ""
}

func resolve(c domain.UpdateCandidate, r owned, snap domain.Snapshot, upstream []domain.DiscoveredSkill) domain.UpdateCandidate {
	recorded := r.Source.Path

	up, err := domain.Locate(r.Record, snap, upstream)

	switch {
	case errors.Is(err, domain.ErrRemoved) && recorded != "" && domain.HasSkillMD(snap.FS, recorded):
		c.Status, c.Reason = domain.StatusCheckFailed, fmt.Sprintf("上流の %s/SKILL.md は有効なスキルではありません", recorded)
		return c
	case errors.Is(err, domain.ErrRemoved):
		c.Status, c.PreviousPath = domain.StatusRemoved, recorded
		return c
	case err != nil:
		c.Status, c.Reason = domain.StatusCheckFailed, err.Error()
		return c
	}

	latest, err := r.Integrity.Sum(snap, up.Path)
	if err != nil {
		c.Status, c.Reason = domain.StatusCheckFailed, err.Error()
		return c
	}

	c.Path, c.LatestHash, c.LatestCommit = up.Path, latest.String(), snap.Commit
	c.Status, c.PreviousPath = domain.ChangeStatus(recorded, up.Path, latest.String() != r.Integrity.String())

	if !c.Applicable() {
		return c
	}

	if c.Content, err = snap.Content(up.Path); err != nil {
		c.Status, c.Reason = domain.StatusCheckFailed, err.Error()
		return c
	}

	if c.Record.Source.ID, err = snap.ID(); err != nil {
		c.Status, c.Reason = domain.StatusCheckFailed, fmt.Sprintf("%s のリポジトリ ID の取得: %v", r.Source.Repo, err)
		return c
	}

	c.Record.Integrity = latest
	c.Record.Source.Path, c.Record.Source.Commit, c.Record.Source.Resolved = up.Path, snap.Commit, snap.Ref

	return c
}

func newCandidates(installed []domain.UpdateCandidate, upstream []domain.DiscoveredSkill, reinstall string) []domain.UpdateCandidate {
	names, paths := map[string]bool{}, map[string]bool{}
	for _, c := range installed {
		names[c.UpstreamName], paths[c.Path] = true, true
	}

	var news []domain.UpdateCandidate

	for _, s := range upstream {
		if !s.Default || names[s.Name] || paths[s.Path] {
			continue
		}

		names[s.Name] = true
		news = append(news, domain.UpdateCandidate{
			SkillName:    s.Name,
			UpstreamName: s.Name,
			Source:       installed[0].Source,
			Ref:          installed[0].Ref,
			Status:       domain.StatusNew,
			Path:         s.Path,
			Reinstall:    reinstall,
		})
	}

	return news
}

func dropInstalledNews(candidates []domain.UpdateCandidate) []domain.UpdateCandidate {
	dirs, names, paths := map[string]bool{}, map[[2]string]bool{}, map[[2]string]bool{}

	for _, c := range candidates {
		if c.Status != domain.StatusNew {
			dirs[c.SkillName] = true
			names[[2]string{c.Source, c.UpstreamName}] = true
			paths[[2]string{c.Source, c.Path}] = c.Path != ""
		}
	}

	listed := map[[2]string]bool{}

	return slices.DeleteFunc(candidates, func(c domain.UpdateCandidate) bool {
		key := [2]string{c.Source, c.SkillName}
		installed := dirs[c.SkillName] || names[key] || paths[[2]string{c.Source, c.Path}]
		drop := c.Status == domain.StatusNew && (installed || listed[key])
		listed[key] = listed[key] || c.Status == domain.StatusNew

		return drop
	})
}

// ApplyUpdate は候補のスキルを上流の内容で置き換えて記録を書き換える。記録に失敗したら
// 置き換えを元に戻す
func (s *Service) ApplyUpdate(ctx context.Context, candidates []domain.UpdateCandidate) error {
	all, err := s.load(ctx)
	if err != nil {
		return err
	}

	srcs := map[string]fs.FS{}
	byStore := map[int][]domain.Record{}

	for _, c := range candidates {
		i := slices.IndexFunc(all, func(r owned) bool { return r.Name == c.SkillName })
		if i < 0 {
			return fmt.Errorf("%s の記録が削除されました", c.SkillName)
		}

		srcs[c.SkillName] = c.Content
		byStore[all[i].store] = append(byStore[all[i].store], c.Record)
	}

	return s.install(ctx, srcs, byStore)
}
