// skolar コマンドはプロジェクトで使うエージェントスキルを git リポジトリから取り込んで管理する
package main

import (
	"os"

	"github.com/h3y6e/skolar/internal/adapter/driven/apm"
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

// open はスキルディレクトリ dir のスキルを apm.lock.yaml、skills-lock.json、gh skill のメタデータの順に記録から探す
func open(dir string) (port.SkillService, func() error) {
	cache := git.NewCache()
	svc := service.New(skillfs.NewWorkspace(dir),
		service.Managed(apm.NewReader(dir), git.NewUpstream(cache, git.Vercel)),
		service.Writable(skillslock.NewStore(dir), git.NewUpstream(cache, git.Vercel)),
		service.Writable(ghskill.NewStore(dir), git.NewUpstream(cache, git.GH)),
	)

	return svc, cache.Close
}
