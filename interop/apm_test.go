//go:build interop

package interop

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// fixtureV1 はフィクスチャリポジトリの最初のコミットで、alpha とルートのスキルが後のコミットで変わる
const fixtureV1 = "a53fc53"

// apmInstall は project に dep を targets へ配置する apm.yml を書き、apm install する
func apmInstall(tb testing.TB, project, dep string, targets ...string) {
	tb.Helper()

	run(tb, project, "git", "init", "-q")

	manifest := "name: probe\nversion: 0.1.0\ntargets: [" + strings.Join(targets, ", ") + "]\ndependencies:\n  apm:\n    - " + dep + "\n"
	if err := os.WriteFile(filepath.Join(project, "apm.yml"), []byte(manifest), 0o644); err != nil {
		tb.Fatal(err)
	}

	run(tb, project, "apm", "install")
}

// skolarFails は skolar が失敗することを確かめ、その標準エラー出力を返す
func skolarFails(t *testing.T, dir string, args ...string) string {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), skolar, args...)
	cmd.Dir = dir

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	if err := cmd.Run(); err == nil {
		t.Fatalf("skolar %s が成功した", strings.Join(args, " "))
	}

	return stderr.String()
}

// trackDefaultBranch はロックファイルから resolved_ref を外し、デフォルトブランチを追う依存を
// その時点でインストールしたときのロックファイルにする
func trackDefaultBranch(t *testing.T, lockPath string) {
	t.Helper()

	lock, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}

	lock = regexp.MustCompile(`(?m)^\s*resolved_ref:.*\n`).ReplaceAll(lock, nil)
	if err := os.WriteFile(lockPath, lock, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestApmFormat(t *testing.T) {
	project := t.TempDir()
	apmInstall(t, project, fixtureRepo+"#"+fixtureV1, "agent-skills", "claude")

	trackDefaultBranch(t, filepath.Join(project, "apm.lock.yaml"))

	agents, claude := filepath.Join(project, ".agents", "skills"), filepath.Join(project, ".claude", "skills")
	before := snapshot(t, project)

	t.Run("一覧: apm が複数のターゲットに配置したスキルを、どのディレクトリでも apm.lock.yaml の依存として一覧表示する", func(t *testing.T) {
		for _, dir := range []string{agents, claude} {
			var rec struct {
				Skills []struct {
					SkillName string `json:"skillName"`
					Source    string `json:"source"`
				} `json:"skills"`
			}
			if err := json.Unmarshal([]byte(run(t, project, skolar, "list", "--json", "-d", dir)), &rec); err != nil {
				t.Fatal(err)
			}

			var names []string

			for _, s := range rec.Skills {
				names = append(names, s.SkillName)
				if s.Source != fixtureRepo {
					t.Errorf("%s: source = %q, want %q", s.SkillName, s.Source, fixtureRepo)
				}
			}

			if want := skillNames(t, dir); !slices.Equal(names, want) {
				t.Errorf("%s: list = %v, want %v", dir, names, want)
			}
		}
	})

	t.Run("更新の確認: 上流が進んだスキルを apm の管理として報告し、適用せずに apm update を案内する", func(t *testing.T) {
		out, stderr := runStderr(t, project, skolar, "update", "-y", "-d", agents)

		for _, name := range []string{"alpha", "skolar-fixtures"} {
			if !regexp.MustCompile(`M\s+` + name + `\s+a53fc53 -> \w+\s+apm が管理`).MatchString(out) {
				t.Errorf("%s が apm の管理する更新として報告されない:\n%s", name, out)
			}
		}

		if !strings.Contains(stderr, "apm update で更新してください") {
			t.Errorf("apm update を案内しない:\n%s", stderr)
		}

		assertSameFiles(t, before, snapshot(t, project))
	})

	t.Run("追加と削除: apm が管理するスキルを拒否し、apm.yml も apm.lock.yaml もスキルも変えない", func(t *testing.T) {
		for _, args := range [][]string{
			{"add", fixtureRepo, "-s", "alpha", "-y", "-d", agents},
			{"remove", "alpha", "-y", "-d", agents},
		} {
			if stderr := skolarFails(t, project, args...); !strings.Contains(stderr, "apm が管理しています") {
				t.Errorf("skolar %s が apm の管理を理由にしない:\n%s", args[0], stderr)
			}
		}

		assertSameFiles(t, before, snapshot(t, project))
	})

	t.Run("検証: 配置したファイルの変更を記録したハッシュでオフラインに検出し、ほかのターゲットは検証済みのままにする", func(t *testing.T) {
		run(t, project, skolar, "verify", "-d", agents)

		if err := os.WriteFile(filepath.Join(agents, "alpha", "a.md"), []byte("tampered\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		if stderr := skolarFails(t, project, "verify", "-d", agents); !strings.Contains(stderr, "apm install で復元してください") {
			t.Errorf("verify が apm install を案内しない:\n%s", stderr)
		}

		run(t, project, skolar, "verify", "-d", claude)
	})
}
