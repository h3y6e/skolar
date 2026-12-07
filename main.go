// skolar コマンドはプロジェクトで使うエージェントスキルを git リポジトリから取り込んで管理する
package main

import (
	"os"

	"github.com/h3y6e/skolar/cmd"
	"github.com/h3y6e/skolar/internal/git"
	"github.com/h3y6e/skolar/internal/lock"
	"github.com/h3y6e/skolar/internal/port"
	"github.com/h3y6e/skolar/internal/service"
	"github.com/h3y6e/skolar/internal/skill"
)

var version = "dev"

func main() {
	os.Exit(cmd.Execute(version, open))
}

// open はスキルディレクトリ dir のスキルを skills-lock.json と gh skill のメタデータの順に記録から探す
func open(dir string) (port.SkillService, func() error) {
	cache := git.NewCache()
	svc := service.New(skill.NewWorkspace(dir),
		service.Store{Records: lock.NewStore(dir), Upstream: git.NewUpstream(cache, git.Vercel)},
		service.Store{Records: skill.NewGHStore(dir), Upstream: git.NewUpstream(cache, git.GH)},
	)

	return svc, cache.Close
}
