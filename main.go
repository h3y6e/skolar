// skolar コマンドはプロジェクトで使うエージェントスキルを git リポジトリから取り込んで管理する
package main

import (
	"os"

	skillfs "github.com/h3y6e/skolar/internal/adapter/driven/fs"
	"github.com/h3y6e/skolar/internal/adapter/driven/ghskill"
	"github.com/h3y6e/skolar/internal/adapter/driven/git"
	skillslock "github.com/h3y6e/skolar/internal/adapter/driven/skillslock"
	"github.com/h3y6e/skolar/internal/adapter/driver/cli"
	"github.com/h3y6e/skolar/internal/port"
	"github.com/h3y6e/skolar/internal/service"
)

var version = "dev"

func main() {
	os.Exit(cli.Execute(version, open))
}

// open はスキルディレクトリ dir のスキルを skills-lock.json と gh skill のメタデータの順に記録から探す
func open(dir string) (port.SkillService, func() error) {
	cache := git.NewCache()
	svc := service.New(skillfs.NewWorkspace(dir),
		service.Store{Records: skillslock.NewStore(dir), Upstream: git.NewUpstream(cache, git.Vercel)},
		service.Store{Records: ghskill.NewStore(dir), Upstream: git.NewUpstream(cache, git.GH)},
	)

	return svc, cache.Close
}
