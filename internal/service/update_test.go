package service_test

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/port"
	"github.com/h3y6e/skolar/internal/service"
	"github.com/h3y6e/skolar/internal/testutil"
)

// sourceDirs は add の引数の形式のソースごとに vercel-labs/skills の方式で読むディレクトリを返す
func sourceDirs(t *testing.T, dirs map[string]string) upstream {
	t.Helper()

	return func(repo string) (domain.Snapshot, error) {
		dir, ok := dirs[repo]
		if !ok {
			t.Errorf("unexpected fetch of %q", repo)
			return domain.Snapshot{}, errors.New("unexpected fetch")
		}

		return vercelSnapshot(dir), nil
	}
}

func TestPlanUpdateLocked(t *testing.T) {
	t.Parallel()

	t.Run("ハッシュが一致するとき、状態は最新になる", func(t *testing.T) {
		t.Parallel()
		// Arrange
		src := t.TempDir()
		testutil.WriteFiles(t, src, map[string]string{"skills/my-skill/SKILL.md": "abc123"})
		dir, ws := newWorkspace(t)
		installedDirs(t, dir, "my-skill")
		svc := service.New(ws, lockStore(records{lockRecord("my-skill", "h3y6e/spec-skills", hashOf("abc123"))}, sourceDirs(t, map[string]string{"h3y6e/spec-skills": src})))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		if len(plan.Candidates) != 1 {
			t.Fatalf("candidates = %+v, want 1", plan.Candidates)
		}

		c := plan.Candidates[0]
		if c.SkillName != "my-skill" || c.Status != domain.StatusUpToDate || c.CurrentHash != hashOf("abc123") || c.LatestHash != hashOf("abc123") {
			t.Errorf("candidate = %+v, want my-skill up-to-date with hash of abc123", c)
		}
	})

	t.Run("ハッシュが異なるとき、状態は更新ありになって上流の内容を持つ", func(t *testing.T) {
		t.Parallel()
		// Arrange
		src := t.TempDir()
		testutil.WriteFiles(t, src, map[string]string{"skills/my-skill/SKILL.md": "new-hash"})
		dir, ws := newWorkspace(t)
		installedDirs(t, dir, "my-skill")
		svc := service.New(ws, lockStore(records{lockRecord("my-skill", "h3y6e/spec-skills", hashOf("old-hash"))}, sourceDirs(t, map[string]string{"h3y6e/spec-skills": src})))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		if len(plan.Candidates) != 1 {
			t.Fatalf("candidates = %+v, want 1", plan.Candidates)
		}

		c := plan.Candidates[0]
		if c.Status != domain.StatusUpdateAvailable || c.CurrentHash != hashOf("old-hash") || c.LatestHash != hashOf("new-hash") {
			t.Errorf("candidate = %+v, want update-available from old-hash to new-hash", c)
		}

		if c.Content == nil {
			t.Error("Content = nil, want the upstream skill")
		}
	})

	t.Run("複数のスキルがあるとき、名前順にすべてが解決される", func(t *testing.T) {
		t.Parallel()
		// Arrange
		src := t.TempDir()
		testutil.WriteFiles(t, src, map[string]string{
			"skills/zeta/SKILL.md":  "hash-z",
			"skills/alpha/SKILL.md": "hash-a-new",
		})
		dir, ws := newWorkspace(t)
		installedDirs(t, dir, "zeta", "alpha")
		svc := service.New(ws, lockStore(records{
			lockRecord("zeta", "o/r", hashOf("hash-z")),
			lockRecord("alpha", "o/r", hashOf("hash-a-old")),
		}, sourceDirs(t, map[string]string{"o/r": src})))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		got := make([][2]string, len(plan.Candidates))
		for i, c := range plan.Candidates {
			got[i] = [2]string{c.SkillName, string(c.Status)}
		}

		want := [][2]string{{"alpha", string(domain.StatusUpdateAvailable)}, {"zeta", string(domain.StatusUpToDate)}}
		if !slices.Equal(got, want) {
			t.Errorf("candidates = %v, want %v", got, want)
		}
	})

	t.Run("エントリがあるとき、ソースごとにまとめて候補が解決される", func(t *testing.T) {
		t.Parallel()
		// Arrange
		srcA, srcB := t.TempDir(), t.TempDir()
		testutil.WriteFiles(t, srcA, map[string]string{"skills/skill-x/SKILL.md": "# Skill X updated\n"})
		testutil.WriteFiles(t, srcB, map[string]string{"skills/skill-y/SKILL.md": "# Skill Y same\n"})
		dir, ws := newWorkspace(t)
		installedDirs(t, dir, "skill-x", "skill-y")
		svc := service.New(ws, lockStore(records{
			lockRecord("skill-x", "h3y6e/skills-a", hashOf("old-hash-x")),
			lockRecord("skill-y", "h3y6e/skills-b", hashOf("# Skill Y same\n")),
		}, sourceDirs(t, map[string]string{"h3y6e/skills-a": srcA, "h3y6e/skills-b": srcB})))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		got := byName(plan.Candidates)
		if len(plan.Candidates) != 2 {
			t.Fatalf("candidates = %+v, want 2", plan.Candidates)
		}

		if x := got["skill-x"]; x.Status != domain.StatusUpdateAvailable || x.LatestHash != hashOf("# Skill X updated\n") {
			t.Errorf("skill-x = %+v, want update-available to the upstream hash", x)
		}

		if got["skill-y"].Status != domain.StatusUpToDate {
			t.Errorf("skill-y Status = %q, want %q", got["skill-y"].Status, domain.StatusUpToDate)
		}
	})

	t.Run("エントリがあるとき、ソースと ref ごとにまとめられる", func(t *testing.T) {
		t.Parallel()
		// Arrange
		srcMain, srcFeature := t.TempDir(), t.TempDir()
		testutil.WriteFiles(t, srcMain, map[string]string{"skills/shared-main/SKILL.md": "# Main\n"})
		testutil.WriteFiles(t, srcFeature, map[string]string{"skills/shared-feature/SKILL.md": "# Feature\n"})
		dir, ws := newWorkspace(t)
		installedDirs(t, dir, "shared-main", "shared-feature")

		main, feature := lockRecord("shared-main", "h3y6e/spec-skills", hashOf("stale-main")), lockRecord("shared-feature", "h3y6e/spec-skills", hashOf("stale-feature"))
		main.Source.Ref, feature.Source.Ref = "main", "feature/install"
		svc := service.New(ws, lockStore(records{main, feature}, sourceDirs(t, map[string]string{
			"h3y6e/spec-skills#main":            srcMain,
			"h3y6e/spec-skills#feature/install": srcFeature,
		})))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		got := byName(plan.Candidates)
		if len(plan.Candidates) != 2 {
			t.Fatalf("candidates = %+v, want 2", plan.Candidates)
		}

		if c := got["shared-main"]; c.Ref != "main" || c.LatestHash != hashOf("# Main\n") {
			t.Errorf("shared-main = %+v, want ref main with the main hash", c)
		}

		if c := got["shared-feature"]; c.Ref != "feature/install" || c.LatestHash != hashOf("# Feature\n") {
			t.Errorf("shared-feature = %+v, want ref feature/install with the feature hash", c)
		}
	})

	t.Run("複数のソースがあるとき、並行に取得される", func(t *testing.T) {
		t.Parallel()
		// Arrange
		srcA, srcB := t.TempDir(), t.TempDir()
		testutil.WriteFiles(t, srcA, map[string]string{"skills/alpha/SKILL.md": "# Alpha\n"})
		testutil.WriteFiles(t, srcB, map[string]string{"skills/beta/SKILL.md": "# Beta\n"})
		dir, ws := newWorkspace(t)
		installedDirs(t, dir, "alpha", "beta")

		dirs := map[string]string{"h3y6e/skills-a": srcA, "h3y6e/skills-b": srcB}
		started := make(chan string, len(dirs))
		release := make(chan struct{})
		svc := service.New(ws, lockStore(records{
			lockRecord("alpha", "h3y6e/skills-a", hashOf("stale-a")),
			lockRecord("beta", "h3y6e/skills-b", hashOf("stale-b")),
		}, upstream(func(repo string) (domain.Snapshot, error) {
			started <- repo

			<-release

			return vercelSnapshot(dirs[repo]), nil
		})))

		// Act
		done := make(chan port.UpdatePlan)

		go func() {
			plan, _ := svc.PlanUpdate(t.Context(), port.UpdateRequest{Progress: func(int, int) {}})
			done <- plan
		}()

		seen := map[string]bool{}
		for len(seen) < len(dirs) {
			select {
			case repo := <-started:
				seen[repo] = true
			case <-time.After(200 * time.Millisecond):
				t.Fatalf("expected %d concurrent fetches, got %d", len(dirs), len(seen))
			}
		}

		close(release)

		// Assert
		select {
		case plan := <-done:
			if len(plan.Candidates) != 2 {
				t.Errorf("candidates = %+v, want 2", plan.Candidates)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("PlanUpdate() did not finish")
		}
	})

	t.Run("記録された上流の SKILL.md が不正なとき、削除とは報告せず確認が失敗する", func(t *testing.T) {
		t.Parallel()
		// Arrange
		src := t.TempDir()
		testutil.WriteFiles(t, src, map[string]string{"skills/a/SKILL.md": "---\nname: a\ncompatibility: MCP (tools: x)\n---\n"})
		_, ws := newWorkspace(t)
		r := lockRecord("a", "o/r", hashOf("h"))
		r.Source.Path = "skills/a"
		svc := service.New(ws, lockStore(records{r}, sourceDirs(t, map[string]string{"o/r": src})))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		if len(plan.Candidates) != 1 || plan.Candidates[0].Status != domain.StatusCheckFailed {
			t.Errorf("candidates = %+v, want a check-failed", plan.Candidates)
		}
	})

	t.Run("ロックファイルと gh skill のインストールが同じソースを共有するとき、どちらにも未インストールのスキルは 1 度だけ列挙される", func(t *testing.T) {
		t.Parallel()
		// Arrange
		src := t.TempDir()
		testutil.WriteFiles(t, src, map[string]string{
			"skills/a/SKILL.md": "# A\n",
			"skills/b/SKILL.md": "# B\n",
			"skills/c/SKILL.md": "# C\n",
		})
		dir, ws := newWorkspace(t)
		installedDirs(t, dir, "a")
		writeGHSkill(t, dir, "b", domain.SourceMetadata{RepoURL: "https://github.com/o/r", TreeSHA: "t", Path: "skills/b"})

		a := lockRecord("a", "o/r", "")
		a.Source.Path = "skills/a"
		svc := service.New(ws,
			lockStore(records{a}, sourceDirs(t, map[string]string{"o/r": src})),
			ghStore(dir, upstream(func(string) (domain.Snapshot, error) { return ghSnapshot(t, src, "t", nil), nil })),
		)

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		var news []string

		for _, c := range plan.Candidates {
			if c.Status == domain.StatusNew {
				news = append(news, c.SkillName)
			}
		}

		if !slices.Equal(news, []string{"c"}) {
			t.Errorf("new skills = %v, want [c]", news)
		}
	})

	t.Run("1 つのソースを取得できないとき、そのスキルだけが確認に失敗する", func(t *testing.T) {
		t.Parallel()
		// Arrange
		good := t.TempDir()
		testutil.WriteFiles(t, good, map[string]string{"skills/b/SKILL.md": "# B\n"})
		dir, ws := newWorkspace(t)
		installedDirs(t, dir, "a", "b")

		svc := service.New(ws, lockStore(records{
			lockRecord("a", "bad/source", hashOf("h")),
			lockRecord("b", "good/source", hashOf("h")),
		}, upstream(func(repo string) (domain.Snapshot, error) {
			if repo == "bad/source" {
				return domain.Snapshot{}, errors.New("clone failed")
			}

			return vercelSnapshot(good), nil
		})))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		got := []domain.Status{plan.Candidates[0].Status, plan.Candidates[1].Status}
		if !slices.Equal(got, []domain.Status{domain.StatusCheckFailed, domain.StatusUpdateAvailable}) {
			t.Errorf("statuses = %v, want check-failed for a and update-available for b", got)
		}
	})

	t.Run("記録がないとき、取得せずインストール済みのスキルがないと報告する", func(t *testing.T) {
		t.Parallel()
		// Arrange
		_, ws := newWorkspace(t)
		svc := service.New(ws, lockStore(records{}, noUpstream(t)))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		if plan.Installed || len(plan.Candidates) != 0 {
			t.Errorf("plan = %+v, want nothing installed", plan)
		}
	})

	t.Run("未対応のソース種別があるとき、スキップされる", func(t *testing.T) {
		t.Parallel()
		// Arrange
		src, localSrc := t.TempDir(), t.TempDir()
		testutil.WriteFiles(t, src, map[string]string{"skills/supported-skill/SKILL.md": "# Supported\n"})
		testutil.WriteFiles(t, localSrc, map[string]string{"skills/local-skill/SKILL.md": "# Local\n"})
		dir, ws := newWorkspace(t)
		installedDirs(t, dir, "supported-skill", "local-skill")

		local := lockRecord("local-skill", localSrc, hashOf("# Local\n"))
		local.Source.Type = domain.SourceLocal
		wellKnown := lockRecord("wellknown-skill", "mintlify/docs", hashOf("wkhash"))
		wellKnown.Source.Type = "well-known"
		npm := lockRecord("npm-skill", "my-npm-pkg", hashOf("npmhash"))
		npm.Source.Type = "node_modules"
		svc := service.New(ws, lockStore(records{lockRecord("supported-skill", "h3y6e/spec-skills", hashOf("# Supported\n")), local, wellKnown, npm},
			sourceDirs(t, map[string]string{"h3y6e/spec-skills": src, localSrc: localSrc})))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		var names []string
		for _, c := range plan.Candidates {
			names = append(names, c.SkillName)
		}

		if !slices.Equal(names, []string{"local-skill", "supported-skill"}) {
			t.Errorf("candidate names = %v, want [local-skill supported-skill]", names)
		}

		want := []domain.SkippedEntry{{SkillName: "npm-skill", SourceType: "node_modules"}, {SkillName: "wellknown-skill", SourceType: "well-known"}}
		if !slices.Equal(plan.Skipped, want) {
			t.Errorf("skipped = %+v, want %+v", plan.Skipped, want)
		}
	})
}

func TestPlanUpdateBySkillPath(t *testing.T) {
	t.Parallel()

	type skillAt struct{ name, path, body string }

	type want struct {
		name   string
		status domain.Status
		path   string
	}

	file := func(s skillAt) string { return "---\nname: " + s.name + "\n---\n" + s.body }

	for _, tc := range []struct {
		name     string
		recorded string
		hash     string
		upstream []skillAt
		want     []want
	}{
		{
			"記録されたパスが上流にあるとき、別のディレクトリが同名でもそのパスのスキルと比較される",
			".claude/skills/dup", "b",
			[]skillAt{{"dup", "skills/dup", "a"}, {"dup", ".claude/skills/dup", "b"}},
			[]want{{"dup", domain.StatusUpToDate, ".claude/skills/dup"}},
		},
		{
			"記録されたパスがなくなり同名の上流スキルが 1 つあるとき、スキルはそこへ移動したと判定される",
			"old/dup", "a",
			[]skillAt{{"dup", "skills/dup", "a"}},
			[]want{{"dup", domain.StatusMoved, "skills/dup"}},
		},
		{
			"記録されたパスがなくなり同名の上流スキルもないとき、スキルは上流で削除されたと判定される",
			"skills/dup", "a",
			[]skillAt{{"other", "skills/other", "a"}},
			[]want{{"dup", domain.StatusRemoved, ""}, {"other", domain.StatusNew, "skills/other"}},
		},
		{
			"インストール済みスキルのパスが別の上流スキルの名前と同じとき、その上流スキルは新規のままになる",
			"other", "a",
			[]skillAt{{"dup", "other", "a"}, {"other", "skills/other", "b"}},
			[]want{{"dup", domain.StatusUpToDate, "other"}, {"other", domain.StatusNew, "skills/other"}},
		},
		{
			"記録されたパスがなく同名の上流スキルが 2 つあるとき、曖昧として確認が失敗する",
			"", "a",
			[]skillAt{{"dup", "skills/dup", "a"}, {"dup", ".claude/skills/dup", "b"}},
			[]want{{"dup", domain.StatusCheckFailed, ""}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			src := t.TempDir()
			for _, s := range tc.upstream {
				testutil.WriteFiles(t, src, map[string]string{path.Join(s.path, "SKILL.md"): file(s)})
			}

			dir, ws := newWorkspace(t)
			installedDirs(t, dir, "dup")

			r := lockRecord("dup", "o/r", hashOf(file(skillAt{"dup", "", tc.hash})))
			r.Source.Path = tc.recorded
			svc := service.New(ws, lockStore(records{r}, sourceDirs(t, map[string]string{"o/r": src})))

			// Act
			plan := planUpdate(t, svc, port.UpdateRequest{})

			// Assert
			got := make([]want, len(plan.Candidates))
			for i, c := range plan.Candidates {
				got[i] = want{c.SkillName, c.Status, c.Path}
			}

			if !slices.Equal(got, tc.want) {
				t.Errorf("candidates = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestPlanUpdateTracked(t *testing.T) {
	t.Parallel()

	meta := func(treeSHA, path string) domain.SourceMetadata {
		return domain.SourceMetadata{RepoURL: "https://github.com/o/r", Ref: "refs/tags/v1.0.0", TreeSHA: treeSHA, Path: path}
	}

	repoOf := func(t *testing.T, files map[string]string, tree string) upstream {
		t.Helper()

		return func(string) (domain.Snapshot, error) {
			dir := t.TempDir()
			testutil.WriteFiles(t, dir, files)

			return ghSnapshot(t, dir, tree, nil), nil
		}
	}

	t.Run("ルートのスキルの上流の SKILL.md が不正なとき、削除と誤認されず候補は失敗する", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir, ws := newWorkspace(t)
		writeGHSkill(t, dir, "whole", meta("tree-1", "."))
		svc := service.New(ws, ghStore(dir, repoOf(t, map[string]string{"SKILL.md": "---\nname: [\n---\n"}, "tree-2")))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		if len(plan.Candidates) != 1 || plan.Candidates[0].Status != domain.StatusCheckFailed {
			t.Errorf("candidates = %+v, want one check-failed", plan.Candidates)
		}
	})

	t.Run("上流のスキルのディレクトリがシンボリックリンクのとき、リンク先を読まず候補は失敗する", func(t *testing.T) {
		t.Parallel()
		// Arrange
		outside := t.TempDir()
		testutil.WriteFiles(t, outside, map[string]string{"SKILL.md": "---\nname: foo\n---\n", "secret": "s\n"})

		clone := filepath.Join(t.TempDir(), "repo")
		if err := os.MkdirAll(filepath.Join(clone, "skills"), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.Symlink(outside, filepath.Join(clone, "skills", "foo")); err != nil {
			t.Fatal(err)
		}

		dir, ws := newWorkspace(t)
		writeGHSkill(t, dir, "foo", meta("tree-1", "skills/foo"))
		svc := service.New(ws, ghStore(dir, upstream(func(string) (domain.Snapshot, error) {
			return ghSnapshot(t, clone, "tree-2", map[string]string{"skills/foo": "tree-2"}), nil
		})))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		if len(plan.Candidates) != 1 || plan.Candidates[0].Status != domain.StatusCheckFailed {
			t.Errorf("candidates = %+v, want one check-failed", plan.Candidates)
		}
	})

	t.Run("上流のツリー SHA が一致するとき、候補は最新になる", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir, ws := newWorkspace(t)
		writeGHSkill(t, dir, "foo", meta("tree-1", "skills/foo"))
		svc := service.New(ws, ghStore(dir, repoOf(t, map[string]string{"skills/foo/SKILL.md": "# Foo\n"}, "tree-1")))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		if len(plan.Candidates) != 1 {
			t.Fatalf("candidates = %+v, want 1", plan.Candidates)
		}

		if c := plan.Candidates[0]; c.Status != domain.StatusUpToDate || c.CurrentHash != "tree-1" || c.LatestHash != "tree-1" {
			t.Errorf("candidate = %+v, want up-to-date at tree-1", c)
		}
	})

	t.Run("上流のツリー SHA が異なるとき、候補は更新ありになって上流の内容と新しい記録を持つ", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir, ws := newWorkspace(t)
		writeGHSkill(t, dir, "foo", meta("tree-old", "skills/foo"))
		svc := service.New(ws, ghStore(dir, repoOf(t, map[string]string{"skills/foo/SKILL.md": "# Foo v2\n"}, "tree-new")))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		if len(plan.Candidates) != 1 {
			t.Fatalf("candidates = %+v, want 1", plan.Candidates)
		}

		c := plan.Candidates[0]
		if c.Status != domain.StatusUpdateAvailable || c.CurrentHash != "tree-old" || c.LatestHash != "tree-new" || c.Ref != "refs/tags/v2.0.0" {
			t.Fatalf("candidate = %+v, want update-available from tree-old to tree-new at refs/tags/v2.0.0", c)
		}

		if r := c.Record; r.Source.Resolved != "refs/tags/v2.0.0" || r.Integrity != domain.TreeSHA("tree-new") || r.Source.Repo != "o/r" {
			t.Errorf("record = %+v, want o/r at refs/tags/v2.0.0 with tree-new", r)
		}

		data, err := fs.ReadFile(c.Content, "SKILL.md")
		if err != nil || !strings.Contains(string(data), "# Foo v2") {
			t.Errorf("content SKILL.md = %q, %v, want the upstream body", data, err)
		}
	})

	t.Run("上流の SKILL.md が取得したリポジトリの外へのシンボリックリンクのとき、確認はリンク先を変更しない", func(t *testing.T) {
		t.Parallel()
		// Arrange
		outside := filepath.Join(t.TempDir(), "victim.md")
		if err := os.WriteFile(outside, []byte("# Victim\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		dir, ws := newWorkspace(t)
		writeGHSkill(t, dir, "foo", meta("tree-old", "skills/foo"))
		svc := service.New(ws, ghStore(dir, upstream(func(string) (domain.Snapshot, error) {
			clone := t.TempDir()
			if err := os.MkdirAll(filepath.Join(clone, "skills/foo"), 0o755); err != nil {
				t.Fatal(err)
			}

			if err := os.Symlink(outside, filepath.Join(clone, "skills/foo/SKILL.md")); err != nil {
				t.Fatal(err)
			}

			return ghSnapshot(t, clone, "tree-new", nil), nil
		})))

		// Act
		_ = planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		data, err := os.ReadFile(outside)
		if err != nil {
			t.Fatal(err)
		}

		if string(data) != "# Victim\n" {
			t.Errorf("file outside the clone was modified:\n%s", data)
		}
	})

	t.Run("パスも名前も一致する上流スキルがないとき、候補は上流で削除されたと判定される", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir, ws := newWorkspace(t)
		writeGHSkill(t, dir, "foo", meta("tree-1", "skills/foo"))
		svc := service.New(ws, ghStore(dir, repoOf(t, map[string]string{"skills/bar/SKILL.md": "# Bar\n"}, "tree-1")))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		if c := plan.Candidates[1]; c.SkillName != "foo" || c.Status != domain.StatusRemoved || c.PreviousPath != "skills/foo" {
			t.Errorf("candidates = %+v, want foo removed from skills/foo", plan.Candidates)
		}
	})

	t.Run("スキルが上流で移動したとき、候補は新しいパスを記録してほかの上流スキルは新規になる", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir, ws := newWorkspace(t)
		writeGHSkill(t, dir, "foo", meta("tree-1", "skills/old/foo"))
		svc := service.New(ws, ghStore(dir, repoOf(t, map[string]string{"skills/foo/SKILL.md": "# Foo\n", "skills/bar/SKILL.md": "# Bar\n"}, "tree-1")))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		if len(plan.Candidates) != 2 {
			t.Fatalf("candidates = %+v, want foo and bar", plan.Candidates)
		}

		bar, foo := plan.Candidates[0], plan.Candidates[1]
		if foo.Status != domain.StatusMoved || foo.PreviousPath != "skills/old/foo" || foo.Path != "skills/foo" {
			t.Errorf("foo = %+v, want moved from skills/old/foo to skills/foo", foo)
		}

		if got := foo.Record.Source.Path; got != "skills/foo" {
			t.Errorf("recorded path = %q, want skills/foo", got)
		}

		if bar.Status != domain.StatusNew || bar.Path != "skills/bar" {
			t.Errorf("bar = %+v, want new at skills/bar", bar)
		}
	})

	t.Run("スキルが固定されているとき、候補は取得せずに固定と報告する", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir, ws := newWorkspace(t)
		pinned := meta("tree-1", "skills/foo")
		pinned.Pinned = "v1.0.0"
		writeGHSkill(t, dir, "foo", pinned)
		svc := service.New(ws, ghStore(dir, noUpstream(t)))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		if c := plan.Candidates[0]; c.Status != domain.StatusPinned || c.Reason != "v1.0.0" {
			t.Errorf("candidate = %+v, want pinned at v1.0.0", c)
		}
	})

	t.Run("スキルがローカルのパスからインストールされているとき、候補は取得せずにローカルと報告する", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir, ws := newWorkspace(t)
		writeGHSkill(t, dir, "mine", domain.SourceMetadata{LocalPath: "/home/user/skills/mine"})
		svc := service.New(ws, ghStore(dir, noUpstream(t)))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		if c := plan.Candidates[0]; c.Status != domain.StatusLocal || c.Reason != "/home/user/skills/mine" {
			t.Errorf("candidate = %+v, want local from /home/user/skills/mine", c)
		}
	})

	t.Run("リポジトリを取得できないとき、そのスキルは確認失敗になってほかのリポジトリは解決される", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir, ws := newWorkspace(t)
		gone := meta("tree-1", "skills/gone")
		gone.RepoURL = "https://github.com/o/gone"
		writeGHSkill(t, dir, "gone", gone)
		writeGHSkill(t, dir, "foo", meta("tree-2", "skills/foo"))
		svc := service.New(ws, ghStore(dir, upstream(func(repo string) (domain.Snapshot, error) {
			if repo == "o/gone" {
				return domain.Snapshot{}, errors.New("repository not found")
			}

			src := t.TempDir()
			testutil.WriteFiles(t, src, map[string]string{"skills/foo/SKILL.md": "# Foo\n"})

			return ghSnapshot(t, src, "tree-2", nil), nil
		})))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		got := byName(plan.Candidates)
		if len(plan.Candidates) != 2 || got["gone"].Status != domain.StatusCheckFailed || got["foo"].Status != domain.StatusUpToDate {
			t.Errorf("candidates = %+v, want gone check-failed and foo up-to-date", plan.Candidates)
		}
	})

	t.Run("上流の 1 つのスキルのフロントマターが不正なとき、そのスキルだけが確認失敗になって同じ階層のスキルは更新ありのままになる", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir, ws := newWorkspace(t)
		writeGHSkill(t, dir, "bad", meta("tree-old", "skills/bad"))
		writeGHSkill(t, dir, "good", meta("tree-old", "skills/good"))
		svc := service.New(ws, ghStore(dir, repoOf(t, map[string]string{
			"skills/bad/SKILL.md":  "---\nname: bad\ncompatibility: MCP (tools: search)\n---\n",
			"skills/good/SKILL.md": "---\nname: good\n---\n",
		}, "tree-new")))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		got := byName(plan.Candidates)
		if got["bad"].Status != domain.StatusCheckFailed || got["good"].Status != domain.StatusUpdateAvailable {
			t.Errorf("candidates = %+v, want bad check-failed and good update-available", plan.Candidates)
		}
	})

	t.Run("スキルに github-path がないとき、候補は取得せずに確認失敗になる", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir, ws := newWorkspace(t)
		writeGHSkill(t, dir, "foo", meta("tree-1", ""))
		svc := service.New(ws, ghStore(dir, noUpstream(t)))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		if c := plan.Candidates[0]; c.Status != domain.StatusCheckFailed || !strings.Contains(c.Reason, "github-path") {
			t.Errorf("candidate = %+v, want check-failed mentioning github-path", c)
		}
	})

	t.Run("2 つのスキルが同じリポジトリを共有するとき、リポジトリは 1 度だけ取得される", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir, ws := newWorkspace(t)
		writeGHSkill(t, dir, "foo", meta("tree-1", "skills/foo"))
		writeGHSkill(t, dir, "bar", meta("tree-2", "skills/bar"))

		var fetches atomic.Int32

		svc := service.New(ws, ghStore(dir, upstream(func(string) (domain.Snapshot, error) {
			fetches.Add(1)

			src := t.TempDir()
			testutil.WriteFiles(t, src, map[string]string{"skills/foo/SKILL.md": "# Foo\n", "skills/bar/SKILL.md": "# Bar\n"})

			return ghSnapshot(t, src, "tree-2", map[string]string{"skills/foo": "tree-1"}), nil
		})))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		if fetches.Load() != 1 {
			t.Errorf("fetches = %d, want 1", fetches.Load())
		}

		if len(plan.Candidates) != 2 {
			t.Fatalf("candidates = %+v, want 2", plan.Candidates)
		}

		for _, c := range plan.Candidates {
			if c.Status != domain.StatusUpToDate {
				t.Errorf("%s Status = %q, want up-to-date", c.SkillName, c.Status)
			}
		}
	})
}

func TestPlanUpdateBySource(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) *service.Service {
		t.Helper()

		dir, ws := newWorkspace(t)
		writeGHSkill(t, dir, "alpha", domain.SourceMetadata{RepoURL: "https://github.com/h3y6e/spec-skills", TreeSHA: "t", Path: "skills/alpha"})
		writeGHSkill(t, dir, "beta", domain.SourceMetadata{RepoURL: "https://github.com/obra/superpowers", TreeSHA: "t", Path: "skills/beta"})
		writeGHSkill(t, dir, "pinned", domain.SourceMetadata{RepoURL: "https://github.com/h3y6e/spec-skills", TreeSHA: "t", Path: "skills/pinned", Pinned: "v1"})
		writeGHSkill(t, dir, "local", domain.SourceMetadata{LocalPath: "/home/user/skills/local"})
		writeGHSkill(t, dir, "spoofed", domain.SourceMetadata{RepoURL: "https://internal.example/h3y6e/spec-skills", TreeSHA: "t", Path: "skills/spoofed"})

		return service.New(ws, ghStore(dir, upstream(failingUpstream)))
	}

	for _, tc := range []struct {
		name   string
		source string
		want   []string
	}{
		{"ソースが空のとき、全スキルが確認される", "", []string{"alpha", "beta", "local", "pinned", "spoofed"}},
		{"ソースを指定したとき、そのリポジトリの固定されていないスキルだけが確認され、github.com 以外のリポジトリは一致しない", "h3y6e/spec-skills", []string{"alpha"}},
		{"ソースに ref があるとき、その ref に固定されたスキルだけが確認される", "h3y6e/spec-skills#v1", []string{"pinned"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			svc := setup(t)

			// Act
			plan := planUpdate(t, svc, port.UpdateRequest{Source: tc.source})

			// Assert
			var names []string
			for _, c := range plan.Candidates {
				names = append(names, c.SkillName)
			}

			if !slices.Equal(names, tc.want) {
				t.Errorf("candidates = %v, want %v", names, tc.want)
			}
		})
	}

	t.Run("ソースが不正なとき、エラーが返る", func(t *testing.T) {
		t.Parallel()
		// Arrange
		svc := setup(t)

		// Act
		_, err := svc.PlanUpdate(t.Context(), port.UpdateRequest{Source: "::invalid::", Progress: func(int, int) {}})

		// Assert
		if err == nil {
			t.Fatal("PlanUpdate() error = nil, want an invalid source error")
		}
	})
}

func TestList(t *testing.T) {
	t.Parallel()

	t.Run("同じ名前のスキルを 2 つの形式が記録しているとき、先の形式の記録が採られる", func(t *testing.T) {
		t.Parallel()
		// Arrange
		_, ws := newWorkspace(t)
		managed := lockRecord("managed", "o/r", "h")
		other := lockRecord("managed", "o/other", "h")
		foreign := lockRecord("foreign", "o/r", "h")
		svc := service.New(ws, lockStore(records{managed}, noUpstream(t)), lockStore(records{other, foreign}, noUpstream(t)))

		// Act
		got, err := svc.List(t.Context())
		// Assert
		if err != nil {
			t.Fatal(err)
		}

		if len(got) != 2 || got[0].Name != "foreign" || got[1].Source.Repo != "o/r" {
			t.Errorf("List() = %+v, want foreign and managed from the first store", got)
		}
	})
}
