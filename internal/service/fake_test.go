package service_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	skillfs "github.com/h3y6e/skolar/internal/adapter/driven/fs"
	"github.com/h3y6e/skolar/internal/adapter/driven/ghskill"
	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/port"
	"github.com/h3y6e/skolar/internal/service"
	"github.com/h3y6e/skolar/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

// records は固定の記録を返し、書き込みを受け付けない RecordWriter である
type records []domain.Record

func (r records) Load(context.Context) ([]domain.Record, error) { return r, nil }

var errNotRecorded = errors.New("固定の記録には書き込まない")

func (records) Accepts(domain.Source) error { return errNotRecorded }

func (records) Sum(domain.Snapshot, string) (domain.Integrity, error) { return nil, errNotRecorded }

func (records) Put(context.Context, []domain.Record) error { return errNotRecorded }

func (records) Delete(context.Context, []string) error { return errNotRecorded }

// upstream は latest でスナップショットを返す Upstream である
type upstream func(repo string) (domain.Snapshot, error)

func (u upstream) Latest(_ context.Context, repo string) (domain.Snapshot, error) { return u(repo) }

func (u upstream) Tree(context.Context, string, ...string) (map[string]fs.FS, map[string]error) {
	panic("Tree は呼ばれない")
}

func noUpstream(t *testing.T) upstream {
	t.Helper()

	return func(repo string) (domain.Snapshot, error) {
		t.Fatalf("unexpected fetch of %q", repo)
		return domain.Snapshot{}, nil
	}
}

func failingUpstream(repo string) (domain.Snapshot, error) {
	return domain.Snapshot{}, fmt.Errorf("%s: repository not found", repo)
}

// vercelSnapshot は git.Vercel の Upstream と同じく dir を vercel-labs/skills の方式で読むスナップショットを返す
func vercelSnapshot(dir string) domain.Snapshot {
	repo := os.DirFS(dir)

	return domain.Snapshot{
		Ref: "refs/heads/main", FS: repo, Content: content(repo, domain.VercelFiles),
		ID: func() (string, error) { return "", nil },
	}
}

// ghSnapshot は git.GH の Upstream と同じく dir を gh skill の方式で読むスナップショットを返す。
// ツリー SHA は trees にあればその値、なければ tree になる
func ghSnapshot(t *testing.T, dir, tree string, trees map[string]string) domain.Snapshot {
	t.Helper()

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = root.Close() })

	treeSHA := func(path string) (string, error) {
		if sha, ok := trees[path]; ok {
			return sha, nil
		}

		if _, err := fs.Stat(root.FS(), path); err != nil {
			return "", err
		}

		return tree, nil
	}

	return domain.Snapshot{
		Ref: "refs/tags/v2.0.0", FS: root.FS(), Content: content(root.FS(), ghFiles), TreeSHA: treeSHA,
		ID: func() (string, error) { return "", nil }, Direct: true,
	}
}

func content(repo fs.FS, read func(fs.FS) ([]domain.File, error)) func(string) (fs.FS, error) {
	return func(dir string) (fs.FS, error) {
		sub, err := domain.Sub(repo, dir)
		if err != nil {
			return nil, err
		}

		files, err := read(sub)
		if err != nil {
			return nil, err
		}

		m := fstest.MapFS{}
		for _, f := range files {
			m[f.Path] = &fstest.MapFile{Data: f.Data, Mode: f.Mode}
		}

		return m, nil
	}
}

func ghFiles(src fs.FS) ([]domain.File, error) {
	info, err := fs.Stat(src, ".")
	if err != nil {
		return nil, err
	}

	if !info.IsDir() {
		return nil, errors.New("スキルがディレクトリではありません")
	}

	var files []domain.File

	err = fs.WalkDir(src, ".", func(rel string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && d.Name() == ".git":
			return fs.SkipDir
		case d.Type().IsRegular():
			data, err := fs.ReadFile(src, rel)
			files = append(files, domain.File{Path: rel, Mode: 0o644, Data: data})

			return err
		case d.Type()&fs.ModeSymlink != 0:
			target, err := fs.ReadLink(src, rel)
			files = append(files, domain.File{Path: rel, Mode: 0o644, Data: []byte(target)})

			return err
		}

		return nil
	})

	return files, err
}

// lockStore は vercel-labs/skills のロックファイルの記録 rs を u から更新する形式である
func lockStore(rs records, u port.Upstream) service.Store {
	return service.Writable(rs, u)
}

// ghStore はスキルディレクトリ dir の gh skill のメタデータを u から更新する形式である
func ghStore(dir string, u port.Upstream) service.Store {
	return service.Writable(ghskill.NewStore(dir), u)
}

// installedDirs は dir に names のスキルのインストール済みのディレクトリを作る
func installedDirs(t *testing.T, dir string, names ...string) {
	t.Helper()

	for _, name := range names {
		testutil.WriteFiles(t, dir, map[string]string{name + "/SKILL.md": "# installed " + name + "\n"})
	}
}

// writeGHSkill は dir に gh skill のメタデータを持つスキル name を書く
func writeGHSkill(t *testing.T, dir, name string, meta domain.SourceMetadata) {
	t.Helper()

	data, err := domain.InjectSourceMetadata("# "+name+"\n", meta)
	if err != nil {
		t.Fatal(err)
	}

	testutil.WriteFiles(t, dir, map[string]string{name + "/SKILL.md": data})
}

func planUpdate(t *testing.T, svc *service.Service, req port.UpdateRequest) port.UpdatePlan {
	t.Helper()

	req.Progress = func(int, int) {}

	plan, err := svc.PlanUpdate(t.Context(), req)
	if err != nil {
		t.Fatalf("PlanUpdate() error = %v", err)
	}

	return plan
}

func byName(candidates []domain.UpdateCandidate) map[string]domain.UpdateCandidate {
	m := map[string]domain.UpdateCandidate{}
	for _, c := range candidates {
		m[c.SkillName] = c
	}

	return m
}

func hashOf(content string) string {
	hash, err := domain.ComputeHash(fstest.MapFS{"SKILL.md": {Data: []byte(content)}})
	if err != nil {
		panic(err)
	}

	return hash
}

func lockRecord(name, repo, hash string) domain.Record {
	return domain.Record{
		Name: name, Upstream: name, Source: domain.Source{Type: domain.SourceGitHub, Repo: repo},
		Integrity: domain.ContentHash(hash),
	}
}

func newWorkspace(t *testing.T) (string, *skillfs.Workspace) {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "skills")

	return dir, skillfs.NewWorkspace(dir)
}
