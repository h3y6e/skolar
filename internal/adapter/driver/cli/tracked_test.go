package cli_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/h3y6e/skolar/internal/adapter/driven/git"
	skillslock "github.com/h3y6e/skolar/internal/adapter/driven/skillslock"
	"github.com/h3y6e/skolar/internal/adapter/driver/cli"
	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/testutil"
)

func initBareRepoWithTwoTags(t *testing.T) string {
	t.Helper()

	work := testutil.InitWorkRepo(t)
	testutil.Commit(t, work, "v1", map[string]string{
		"skills/alpha/SKILL.md": "# Alpha v1\n",
		"skills/beta/SKILL.md":  "# Beta v1\n",
	})
	testutil.Git(t, work, "tag", "v1.0.0")
	testutil.Commit(t, work, "v2", map[string]string{
		"skills/alpha/SKILL.md": "# Alpha v2\n",
		"skills/beta/SKILL.md":  "# Beta v2\n",
	})
	testutil.Git(t, work, "tag", "v2.0.0")

	return testutil.BareClone(t, work)
}

func stubGitHubTransport(t *testing.T, canonical, bareURL, release string) {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/repos/"+canonical:
			_ = json.NewEncoder(w).Encode(map[string]int{"id": 1})
		case r.URL.Path == "/repos/"+canonical+"/releases/latest" && release != "":
			_ = json.NewEncoder(w).Encode(map[string]string{"tag_name": release})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	t.Setenv("GH_TOKEN", "test")

	orig := git.GitHubAPIURL
	git.GitHubAPIURL = srv.URL

	t.Cleanup(func() { git.GitHubAPIURL = orig })

	repoURL := "https://github.com/" + canonical

	t.Setenv("GIT_CONFIG_COUNT", "3")
	t.Setenv("GIT_CONFIG_KEY_0", "url."+bareURL+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", repoURL)
	t.Setenv("GIT_CONFIG_KEY_1", "url."+bareURL+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_1", repoURL+".git")
	t.Setenv("GIT_CONFIG_KEY_2", "url."+bareURL+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_2", "git@github.com:"+canonical+".git")
}

func runSkills(t *testing.T, args ...string) (string, error) {
	t.Helper()

	var out bytes.Buffer

	root := newRootCmd()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()

	return out.String(), err
}

func readMetadata(t *testing.T, skillsDir, name string) domain.SourceMetadata {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(skillsDir, name, "SKILL.md"))
	if err != nil {
		t.Fatalf("expected %s/SKILL.md: %v", name, err)
	}

	meta, err := domain.ParseSourceMetadata(string(data))
	if err != nil {
		t.Fatalf("ParseSourceMetadata() error = %v", err)
	}

	return meta
}

func TestAddTrackedMode(t *testing.T) {
	t.Run("ロックファイルがないとき、追加はロックファイルを作らず gh skill 形式でインストールする", func(t *testing.T) {
		// Arrange
		stubGitHubTransport(t, "h3y6e/spec-skills", initBareRepoWithTwoTags(t), "v2.0.0")
		skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")

		// Act
		output, err := runSkills(t, "add", "-s", "alpha", "-d", skillsDir, "h3y6e/spec-skills")
		// Assert
		if err != nil {
			t.Fatalf("add: %v", err)
		}

		if !strings.Contains(output, "インストール "+filepath.Join(skillsDir, "alpha")) {
			t.Errorf("output = %q, want it to contain %q", output, "インストール "+filepath.Join(skillsDir, "alpha"))
		}

		meta := readMetadata(t, skillsDir, "alpha")
		if meta.RepoURL != "https://github.com/h3y6e/spec-skills" {
			t.Errorf("RepoURL = %q", meta.RepoURL)
		}

		if meta.Ref != "refs/tags/v2.0.0" {
			t.Errorf("Ref = %q, want %q (latest release)", meta.Ref, "refs/tags/v2.0.0")
		}

		if meta.TreeSHA == "" || meta.Path != "skills/alpha" || meta.Pinned != "" || meta.RepoID != "1" {
			t.Errorf("unexpected metadata: %+v", meta)
		}

		if _, err := os.Stat(skillslock.FilePath(skillsDir)); !errors.Is(err, os.ErrNotExist) {
			t.Error("no lockfile should be created in gh skill format")
		}
	})

	t.Run("ソースが SSH の URL のとき、追加は最新リリースでインストールする", func(t *testing.T) {
		// Arrange
		stubGitHubTransport(t, "h3y6e/spec-skills", initBareRepoWithTwoTags(t), "v1.0.0")
		skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")

		// Act
		_, err := runSkills(t, "add", "-s", "alpha", "-d", skillsDir, "git@github.com:h3y6e/spec-skills.git")
		// Assert
		if err != nil {
			t.Fatalf("add: %v", err)
		}

		if meta := readMetadata(t, skillsDir, "alpha"); meta.Ref != "refs/tags/v1.0.0" {
			t.Errorf("Ref = %q, want %q (latest release)", meta.Ref, "refs/tags/v1.0.0")
		}
	})

	t.Run("ロックファイルがあるとき、追加はメタデータを埋め込まずロックモードを使う", func(t *testing.T) {
		// Arrange
		bareURL := initBareRepoWithTwoTags(t)
		stubGitHubTransport(t, "h3y6e/spec-skills", bareURL, "v2.0.0")
		skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")

		seed := skillslock.File{Version: skillslock.Version, Skills: map[string]skillslock.Entry{}}
		if err := skillslock.WriteFile(skillslock.FilePath(skillsDir), seed); err != nil {
			t.Fatalf("seed lockfile: %v", err)
		}

		// Act
		_, err := runSkills(t, "add", "-s", "alpha", "-d", skillsDir, bareURL)
		// Assert
		if err != nil {
			t.Fatalf("add: %v", err)
		}

		lf, err := skillslock.ReadFile(skillslock.FilePath(skillsDir))
		if err != nil {
			t.Fatalf("read lockfile: %v", err)
		}

		if _, ok := lf.Skills["alpha"]; !ok {
			t.Error("lockfile should contain alpha in lock mode")
		}

		data, err := os.ReadFile(filepath.Join(skillsDir, "alpha", "SKILL.md"))
		if err != nil {
			t.Fatalf("read SKILL.md: %v", err)
		}

		if string(data) != "# Alpha v2\n" {
			t.Errorf("lock mode must not inject metadata, content = %q", string(data))
		}
	})

	t.Run("ソースが ref フラグメントを使うとき、インストールはそのバージョンに固定される", func(t *testing.T) {
		// Arrange
		stubGitHubTransport(t, "h3y6e/spec-skills", initBareRepoWithTwoTags(t), "v2.0.0")
		skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")

		// Act
		_, err := runSkills(t, "add", "-s", "alpha", "-d", skillsDir, "h3y6e/spec-skills#v1.0.0")
		// Assert
		if err != nil {
			t.Fatalf("add: %v", err)
		}

		meta := readMetadata(t, skillsDir, "alpha")
		if meta.Pinned != "v1.0.0" {
			t.Errorf("Pinned = %q, want %q", meta.Pinned, "v1.0.0")
		}

		if meta.Ref != "refs/tags/v1.0.0" {
			t.Errorf("Ref = %q, want %q", meta.Ref, "refs/tags/v1.0.0")
		}

		data, err := os.ReadFile(filepath.Join(skillsDir, "alpha", "SKILL.md"))
		if err != nil {
			t.Fatalf("read SKILL.md: %v", err)
		}

		if !strings.Contains(string(data), "# Alpha v1") {
			t.Errorf("content = %q, want Alpha v1", string(data))
		}
	})

	t.Run("ソースがローカルでロックファイルもないとき、追加はロックモードを保つ", func(t *testing.T) {
		// Arrange
		bareURL := testutil.BareRepo(t, map[string]string{
			"skills/foo/SKILL.md": "# Foo\n",
		})
		skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")

		// Act
		_, err := runSkills(t, "add", "-d", skillsDir, bareURL)
		// Assert
		if err != nil {
			t.Fatalf("add: %v", err)
		}

		lf, err := skillslock.ReadFile(skillslock.FilePath(skillsDir))
		if err != nil {
			t.Fatalf("read lockfile: %v", err)
		}

		if _, ok := lf.Skills["foo"]; !ok {
			t.Error("local source should use lock mode even without a lockfile")
		}
	})

	t.Run("ソースが github でもローカルでもなくロックファイルもないとき、追加はロックモードに切り替わる", func(t *testing.T) {
		// Arrange
		skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")

		// Act
		_, err := runSkills(t, "add", "-d", skillsDir, "https://gitlab.com/example/repo.git")

		// Assert
		if err == nil {
			t.Fatal("add should fail at clone in lock mode")
		}

		if strings.Contains(err.Error(), "gh skill 形式") {
			t.Errorf("gitlab source must not enter gh skill format, error = %v", err)
		}
	})
}

func TestE2ETrackedLifecycle(t *testing.T) {
	origIsTTY := cli.IsTTY
	cli.IsTTY = func() bool { return false }

	t.Cleanup(func() { cli.IsTTY = origIsTTY })

	stubGitHubTransport(t, "h3y6e/spec-skills", initBareRepoWithTwoTags(t), "v2.0.0")
	skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")

	if _, err := runSkills(t, "add", "-s", "alpha", "-d", skillsDir, "h3y6e/spec-skills"); err != nil {
		t.Fatalf("add: %v", err)
	}

	listOut, err := runSkills(t, "list", "-d", skillsDir)
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	if !strings.Contains(listOut, "alpha") {
		t.Fatalf("list should show alpha, got: %q", listOut)
	}

	checkOut, err := runSkills(t, "update", "--dry-run", "-d", skillsDir)
	if err != nil {
		t.Fatalf("check: %v", err)
	}

	if !strings.Contains(checkOut, "最新 1 件") {
		t.Fatalf("check should report alpha up-to-date, got: %q", checkOut)
	}

	alphaPath := filepath.Join(skillsDir, "alpha", "SKILL.md")
	meta := readMetadata(t, skillsDir, "alpha")
	meta.TreeSHA = "stale-tree-sha"
	data, _ := os.ReadFile(alphaPath)

	tampered, err := domain.InjectSourceMetadata(string(data), meta)
	if err != nil {
		t.Fatalf("InjectSourceMetadata() error = %v", err)
	}

	tampered = strings.Replace(tampered, "# Alpha v2", "# Alpha outdated", 1)
	if err := os.WriteFile(alphaPath, []byte(tampered), 0o644); err != nil {
		t.Fatal(err)
	}

	checkOut, err = runSkills(t, "update", "--dry-run", "-d", skillsDir)
	if err != nil {
		t.Fatalf("check: %v", err)
	}

	if !strings.Contains(checkOut, "  M  alpha  ") {
		t.Fatalf("check should report update available, got: %q", checkOut)
	}

	if _, err := runSkills(t, "update", "-y", "-d", skillsDir); err != nil {
		t.Fatalf("update: %v", err)
	}

	data, _ = os.ReadFile(alphaPath)
	if !strings.Contains(string(data), "# Alpha v2") {
		t.Errorf("update should restore upstream content, got:\n%s", data)
	}

	meta = readMetadata(t, skillsDir, "alpha")
	if meta.TreeSHA == "stale-tree-sha" || meta.TreeSHA == "" {
		t.Errorf("update should refresh github-tree-sha, got %q", meta.TreeSHA)
	}

	if _, err := os.Stat(skillslock.FilePath(skillsDir)); !errors.Is(err, os.ErrNotExist) {
		t.Error("update must not create a lockfile for tracked skills")
	}

	checkOut, err = runSkills(t, "update", "--dry-run", "-d", skillsDir)
	if err != nil {
		t.Fatalf("check after update: %v", err)
	}

	if !strings.Contains(checkOut, "最新 1 件") {
		t.Fatalf("check after update should be up-to-date, got: %q", checkOut)
	}

	if _, err := runSkills(t, "remove", "-y", "-d", skillsDir, "alpha"); err != nil {
		t.Fatalf("remove: %v", err)
	}

	if _, err := os.Stat(filepath.Join(skillsDir, "alpha")); !errors.Is(err, os.ErrNotExist) {
		t.Error("alpha directory should not exist after remove")
	}

	if _, err := os.Stat(skillslock.FilePath(skillsDir)); !errors.Is(err, os.ErrNotExist) {
		t.Error("remove must not create a lockfile for tracked skills")
	}
}

func TestUpdateKeepsGhMetadata(t *testing.T) {
	t.Run("gh が skolar の扱わない github- のキーを書いたスキルを更新するとき、更新はそのキーを残す", func(t *testing.T) {
		// Arrange
		bareURL := initBareRepoWithTwoTags(t)
		stubGitHubTransport(t, "h3y6e/fixture", bareURL, "v2.0.0")
		skillsDir := filepath.Join(t.TempDir(), "skills")
		addSkills(t, "-s", "alpha", "-d", skillsDir, "h3y6e/fixture")
		alphaPath := filepath.Join(skillsDir, "alpha", "SKILL.md")
		meta := readMetadata(t, skillsDir, "alpha")
		meta.TreeSHA = "stale-tree-sha"
		meta.Extra = map[string]any{"github-future": "kept"}
		data, _ := os.ReadFile(alphaPath)

		outdated, err := domain.InjectSourceMetadata(strings.Replace(string(data), "# Alpha v2", "# Alpha outdated", 1), meta)
		if err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(alphaPath, []byte(outdated), 0o644); err != nil {
			t.Fatal(err)
		}

		// Act
		_, err = runSkills(t, "update", "-y", "-d", skillsDir)
		// Assert
		if err != nil {
			t.Fatalf("update: %v", err)
		}

		got := readMetadata(t, skillsDir, "alpha")
		if got.TreeSHA == "stale-tree-sha" || got.Extra["github-future"] != "kept" {
			t.Errorf("metadata = %+v, want refreshed github-tree-sha and github-future kept", got)
		}
	})
}

func TestE2ETrackedPinnedIsSkipped(t *testing.T) {
	origIsTTY := cli.IsTTY
	cli.IsTTY = func() bool { return false }

	t.Cleanup(func() { cli.IsTTY = origIsTTY })

	stubGitHubTransport(t, "h3y6e/spec-skills", initBareRepoWithTwoTags(t), "v2.0.0")
	skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")

	if _, err := runSkills(t, "add", "-s", "alpha", "-d", skillsDir, "h3y6e/spec-skills#v1.0.0"); err != nil {
		t.Fatalf("add: %v", err)
	}

	checkOut, err := runSkills(t, "update", "--dry-run", "-d", skillsDir)
	if err != nil {
		t.Fatalf("check: %v", err)
	}

	if !strings.Contains(checkOut, "固定 1 件") {
		t.Fatalf("check should report alpha pinned, got: %q", checkOut)
	}

	updateOut, err := runSkills(t, "update", "-y", "-d", skillsDir)
	if err != nil {
		t.Fatalf("update: %v", err)
	}

	if updateOut != "固定 1 件\n" {
		t.Fatalf("update should skip pinned alpha, got: %q", updateOut)
	}

	meta := readMetadata(t, skillsDir, "alpha")
	if meta.Pinned != "v1.0.0" || meta.Ref != "refs/tags/v1.0.0" {
		t.Errorf("pinned metadata should be untouched, got %+v", meta)
	}
}

func TestListMixedLockfileAndTrackedSkills(t *testing.T) {
	t.Parallel()

	// Arrange
	skillsDir := filepath.Join(t.TempDir(), ".agents", "skills")

	seed := skillslock.File{
		Version: skillslock.Version,
		Skills: map[string]skillslock.Entry{
			"beta": {Source: "h3y6e/spec-skills", SourceType: "github", ComputedHash: "abc123"},
		},
	}
	if err := skillslock.WriteFile(skillslock.FilePath(skillsDir), seed); err != nil {
		t.Fatalf("seed lockfile: %v", err)
	}

	content, err := domain.InjectSourceMetadata("# Alpha\n", domain.SourceMetadata{
		RepoURL: "https://github.com/h3y6e/agent-skills",
		Ref:     "refs/tags/v2026.7.1",
		TreeSHA: "7a5507a41b20be505102f26e6b75927edd1493fd",
		Path:    "skills/alpha",
	})
	if err != nil {
		t.Fatalf("InjectSourceMetadata() error = %v", err)
	}

	if err := os.MkdirAll(filepath.Join(skillsDir, "alpha"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(skillsDir, "alpha", "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	// Act
	listOut, err := runSkills(t, "list", "-d", skillsDir)
	// Assert
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	if !strings.Contains(listOut, "alpha") || !strings.Contains(listOut, "beta") {
		t.Fatalf("list should show both alpha and beta, got: %q", listOut)
	}
}

func TestUpdateRepoID(t *testing.T) {
	setup := func(t *testing.T, recorded, current string) (string, string) {
		t.Helper()

		bareURL := initBareRepoWithTwoTags(t)
		stubGitHubTransport(t, "h3y6e/fixture", bareURL, "v2.0.0")
		skillsDir := filepath.Join(t.TempDir(), "skills")
		addSkills(t, "-s", "alpha", "-d", skillsDir, "h3y6e/fixture")

		skillMD := filepath.Join(skillsDir, "alpha", "SKILL.md")
		meta := readMetadata(t, skillsDir, "alpha")
		meta.TreeSHA, meta.RepoID = "stale-tree-sha", recorded

		outdated, err := domain.InjectSourceMetadata("# Alpha outdated\n", meta)
		if err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(skillMD, []byte(outdated), 0o644); err != nil {
			t.Fatal(err)
		}

		stubGHRepoID(t, func() (string, error) { return current, nil })

		return skillsDir, skillMD
	}

	t.Run("記録された github-repo-id が現在のリポジトリと違うとき、更新はスキルを変えず理由を表示し、そのリポジトリのスキルを未インストールとして勧めない", func(t *testing.T) {
		// Arrange
		skillsDir, skillMD := setup(t, "1", "2")
		before, _ := os.ReadFile(skillMD)

		// Act
		out, err := runSkills(t, "update", "-y", "-d", skillsDir)

		// Assert
		if err == nil || !strings.Contains(out, "h3y6e/fixture はインストールしたリポジトリではありません (github-repo-id 1、現在は 2)") {
			t.Errorf("update = %v, %q, want a refusal naming the repository IDs", err, out)
		}

		if strings.Contains(out, "未インストール") {
			t.Errorf("update suggested skills of the refused repository: %q", out)
		}

		if after, _ := os.ReadFile(skillMD); string(after) != string(before) {
			t.Errorf("SKILL.md changed:\n%s", after)
		}
	})

	t.Run("github-repo-id が記録されていないとき、更新は現在のリポジトリの ID を記録する", func(t *testing.T) {
		// Arrange
		skillsDir, _ := setup(t, "", "2")

		// Act
		_, err := runSkills(t, "update", "-y", "-d", skillsDir)

		// Assert
		if meta := readMetadata(t, skillsDir, "alpha"); err != nil || meta.RepoID != "2" {
			t.Errorf("update = %v, metadata = %+v, want github-repo-id 2", err, meta)
		}
	})

	t.Run("記録された github-repo-id が現在のリポジトリと同じとき、更新はスキルを更新して github-repo-id を残す", func(t *testing.T) {
		// Arrange
		skillsDir, _ := setup(t, "1", "1")

		// Act
		_, err := runSkills(t, "update", "-y", "-d", skillsDir)

		// Assert
		if meta := readMetadata(t, skillsDir, "alpha"); err != nil || meta.TreeSHA == "stale-tree-sha" || meta.RepoID != "1" {
			t.Errorf("update = %v, metadata = %+v, want updated with github-repo-id 1", err, meta)
		}
	})
}
