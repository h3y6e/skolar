package service_test

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/port"
	"github.com/h3y6e/skolar/internal/service"
	"github.com/h3y6e/skolar/internal/testutil"
)

func fileHash(data string) string {
	sum := sha256.Sum256([]byte(data))

	return "sha256:" + hex.EncodeToString(sum[:])
}

// managedRecords は apm が管理する固定の記録である
type managedRecords struct{ records }

func (managedRecords) ManagedBy() string { return "apm" }

// apmStore は apm が管理する読み取り専用の記録 rs を u から確認する形式である
func apmStore(rs records, u port.Upstream) service.Store {
	return service.Managed(managedRecords{rs}, u)
}

func apmRecord(name, path, content string) domain.Record {
	return domain.Record{
		Name: name, Upstream: name,
		Source:    domain.Source{Type: domain.SourceGitHub, Repo: "o/r", Commit: "old", Path: path},
		Integrity: domain.FileHashes{"SKILL.md": fileHash(content)},
	}
}

func TestReadOnlyStore(t *testing.T) {
	t.Parallel()

	t.Run("読み取り専用の記録のスキルが上流で変わったとき、更新は管理するツールとコミットを報告して適用対象にせず、未インストールのスキルも勧めない", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir, ws := newWorkspace(t)
		installedDirs(t, dir, "alpha", "beta")
		up := t.TempDir()
		testutil.WriteFiles(t, up, map[string]string{
			"skills/alpha/SKILL.md": "---\nname: alpha\ndescription: d\n---\n# v2\n",
			"skills/beta/SKILL.md":  "---\nname: beta\ndescription: d\n---\n# beta\n",
			"skills/gamma/SKILL.md": "---\nname: gamma\ndescription: d\n---\n# gamma\n",
		})
		snap := vercelSnapshot(up)
		snap.Commit = "new"
		svc := service.New(ws, apmStore(records{
			apmRecord("alpha", "", "---\nname: alpha\ndescription: d\n---\n# v1\n"),
			apmRecord("beta", "", "---\nname: beta\ndescription: d\n---\n# beta\n"),
		}, upstream(func(string) (domain.Snapshot, error) { return snap, nil })))

		// Act
		plan := planUpdate(t, svc, port.UpdateRequest{})

		// Assert
		got := byName(plan.Candidates)
		if c := got["alpha"]; c.Status != domain.StatusUpdateAvailable || c.Manager != "apm" || c.Applicable() || c.LatestCommit != "new" {
			t.Errorf("alpha = %+v, want update-available managed by apm, not applicable, latest commit new", c)
		}

		if c := got["beta"]; c.Status != domain.StatusUpToDate {
			t.Errorf("beta = %+v, want up-to-date", c)
		}

		if _, ok := got["gamma"]; ok || len(plan.Candidates) != 2 {
			t.Errorf("candidates = %+v, want no new skill suggested", plan.Candidates)
		}
	})

	t.Run("読み取り専用の記録のスキルを削除しようとしたとき、削除は確認の前に管理するツールを示して拒否する", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir, ws := newWorkspace(t)
		installedDirs(t, dir, "alpha")
		svc := service.New(ws, apmStore(records{apmRecord("alpha", "", "x")}, noUpstream(t)))

		// Act
		err := svc.Remove(t.Context(), port.RemoveRequest{
			Patterns: []string{"alpha"},
			Confirm: func([]string) (bool, error) {
				t.Error("確認を求めた")
				return false, nil
			},
		})

		// Assert
		if err == nil || !strings.Contains(err.Error(), "apm") {
			t.Errorf("Remove() error = %v, want refusal naming apm", err)
		}

		if _, err := ws.Read("alpha"); err != nil {
			t.Errorf("alpha was removed: %v", err)
		}
	})

	t.Run("読み取り専用の記録のスキルを追加しようとしたとき、追加は確認の前に管理するツールを示して拒否する", func(t *testing.T) {
		t.Parallel()
		// Arrange
		dir, ws := newWorkspace(t)
		up := t.TempDir()
		testutil.WriteFiles(t, up, map[string]string{"skills/alpha/SKILL.md": "---\nname: alpha\ndescription: d\n---\n# v2\n"})

		latest := upstream(func(string) (domain.Snapshot, error) { return vercelSnapshot(up), nil })
		svc := service.New(ws, apmStore(records{apmRecord("alpha", "", "x")}, noUpstream(t)), ghStore(dir, latest))

		// Act
		err := svc.Add(t.Context(), port.AddRequest{
			Source: "o/r#main",
			Status: func(string) {},
			Confirm: func([]port.Install) (bool, error) {
				t.Error("確認を求めた")
				return false, nil
			},
		})

		// Assert
		if err == nil || !strings.Contains(err.Error(), "apm") {
			t.Errorf("Add() error = %v, want refusal naming apm", err)
		}
	})
}
