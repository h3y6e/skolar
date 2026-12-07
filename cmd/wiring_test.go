package cmd_test

import (
	"context"
	"io/fs"
	"testing"

	"github.com/h3y6e/skolar/cmd"
	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/git"
	"github.com/h3y6e/skolar/internal/lock"
	"github.com/h3y6e/skolar/internal/port"
	"github.com/h3y6e/skolar/internal/service"
	"github.com/h3y6e/skolar/internal/skill"
	"github.com/spf13/cobra"
)

// ghRepoID と ghTree は gh skill 形式の上流の読み取りをテストで差し替える
var (
	ghRepoID func() (string, error)
	ghTree   func(repo string, revs []string)
)

type ghUpstream struct{ port.Upstream }

func (u ghUpstream) Latest(ctx context.Context, repo string) (domain.Snapshot, error) {
	snap, err := u.Upstream.Latest(ctx, repo)
	if ghRepoID != nil {
		snap.ID = ghRepoID
	}

	return snap, err
}

func (u ghUpstream) Tree(ctx context.Context, repo string, revs ...string) (map[string]fs.FS, map[string]error) {
	if ghTree != nil {
		ghTree(repo, revs)
	}

	return u.Upstream.Tree(ctx, repo, revs...)
}

// open は main と同じ組み立てで、gh skill 形式の上流だけを差し替えられるようにする
func open(dir string) (port.SkillService, func() error) {
	cache := git.NewCache()
	svc := service.New(skill.NewWorkspace(dir),
		service.Store{Records: lock.NewStore(dir), Upstream: git.NewUpstream(cache, git.Vercel)},
		service.Store{Records: skill.NewGHStore(dir), Upstream: ghUpstream{git.NewUpstream(cache, git.GH)}},
	)

	return svc, cache.Close
}

func newRootCmd() *cobra.Command { return cmd.NewRootCmd("test", open) }

func stubGHRepoID(t *testing.T, id func() (string, error)) {
	t.Helper()

	ghRepoID = id

	t.Cleanup(func() { ghRepoID = nil })
}

func stubGHTree(t *testing.T, f func(repo string, revs []string)) {
	t.Helper()

	ghTree = f

	t.Cleanup(func() { ghTree = nil })
}
