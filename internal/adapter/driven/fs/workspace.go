// Package fs はスキルディレクトリのスキルをディレクトリごとに読み書きする
package fs

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/h3y6e/skolar/internal/port"
)

// Workspace はスキルディレクトリのスキルをディレクトリごとに読み書きする
type Workspace struct {
	dir string
}

var _ port.Workspace = (*Workspace)(nil)

// NewWorkspace はスキルディレクトリ dir の Workspace を返す
func NewWorkspace(dir string) *Workspace {
	return &Workspace{dir: filepath.Clean(dir)}
}

// Read はスキル name のディレクトリを返す
func (w *Workspace) Read(name string) (fs.FS, error) {
	dir := filepath.Join(w.dir, name)
	if _, err := os.Lstat(dir); err != nil {
		return nil, err
	}

	return os.DirFS(dir), nil
}

// Remove はスキル name のディレクトリを削除する
func (w *Workspace) Remove(name string) error {
	return os.RemoveAll(filepath.Join(w.dir, name))
}

// Replace は gh skill のインストールと同じく、各スキルをステージしたディレクトリとアトミックに入れ替える。
// 入れ替え前のディレクトリは commit か rollback まで残す
func (w *Workspace) Replace(srcs map[string]fs.FS) (commit, rollback func() error, err error) {
	tx, err := w.stage(srcs)
	if err != nil {
		return nil, nil, err
	}

	if err := tx.apply(); err != nil {
		return nil, nil, errors.Join(err, tx.cleanup())
	}

	return tx.cleanup, func() error { return errors.Join(tx.rollback(), tx.cleanup()) }, nil
}

type stagedSkillReplacement struct {
	Name      string
	StagedDir string
}

type appliedSkillReplacement struct {
	Name      string
	Dir       string
	BackupDir string
}

type replacementTxn struct {
	dir     string
	staged  []stagedSkillReplacement
	applied []appliedSkillReplacement
}

func (w *Workspace) stage(srcs map[string]fs.FS) (*replacementTxn, error) {
	if len(srcs) == 0 {
		return nil, errors.New("適用するスキルの変更がありません")
	}

	if err := os.MkdirAll(w.dir, 0o755); err != nil {
		return nil, fmt.Errorf("インストール先のディレクトリ %q の作成: %w", w.dir, err)
	}

	tx := &replacementTxn{dir: w.dir}
	for _, name := range slices.Sorted(maps.Keys(srcs)) {
		stagedDir, err := tempPath(w.dir, "."+name+".staged-*")
		if err == nil {
			err = os.Mkdir(stagedDir, 0o755)
		}

		if err != nil {
			return nil, errors.Join(fmt.Errorf("%q のステージ用ディレクトリの作成: %w", name, err), tx.cleanup())
		}

		tx.staged = append(tx.staged, stagedSkillReplacement{Name: name, StagedDir: stagedDir})

		if err := copyDir(srcs[name], stagedDir); err != nil {
			return nil, errors.Join(fmt.Errorf("スキル %q のステージ: %w", name, err), tx.cleanup())
		}
	}

	return tx, nil
}

func (tx *replacementTxn) apply() error {
	for _, replacement := range tx.staged {
		backupDir, err := tx.swapIn(replacement)
		if err != nil {
			return errors.Join(err, tx.rollback())
		}

		tx.applied = append(tx.applied, appliedSkillReplacement{
			Name:      replacement.Name,
			Dir:       filepath.Join(tx.dir, replacement.Name),
			BackupDir: backupDir,
		})
	}

	return nil
}

func (tx *replacementTxn) rollback() error {
	var errs []error

	for _, applied := range slices.Backward(tx.applied) {
		if err := os.RemoveAll(applied.Dir); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("適用済みのスキル %q の削除: %w", applied.Name, err))
			continue
		}

		if applied.BackupDir == "" {
			continue
		}

		if err := os.Rename(applied.BackupDir, applied.Dir); err != nil {
			errs = append(errs, fmt.Errorf("%q のバックアップの復元: %w", applied.Name, err))
		}
	}

	tx.applied = nil

	return errors.Join(errs...)
}

func (tx *replacementTxn) cleanup() error {
	var errs []error

	for _, replacement := range tx.staged {
		if replacement.StagedDir == "" {
			continue
		}

		if err := os.RemoveAll(replacement.StagedDir); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("ステージ済みのスキル %q の後始末: %w", replacement.Name, err))
		}
	}

	for _, applied := range tx.applied {
		if applied.BackupDir == "" {
			continue
		}

		if err := os.RemoveAll(applied.BackupDir); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("%q のバックアップの後始末: %w", applied.Name, err))
		}
	}

	return errors.Join(errs...)
}

func (tx *replacementTxn) swapIn(replacement stagedSkillReplacement) (string, error) {
	dst := filepath.Join(tx.dir, replacement.Name)
	backupDir := ""

	if _, err := os.Stat(dst); err == nil {
		path, err := tempPath(tx.dir, "."+replacement.Name+".backup-*")
		if err != nil {
			return "", fmt.Errorf("%q のバックアップの準備: %w", replacement.Name, err)
		}

		if err := os.Rename(dst, path); err != nil {
			return "", fmt.Errorf("既存のスキル %q のバックアップ: %w", replacement.Name, err)
		}

		backupDir = path
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("既存のスキル %q の stat: %w", replacement.Name, err)
	}

	if err := os.Rename(replacement.StagedDir, dst); err != nil {
		if backupDir != "" {
			_ = os.Rename(backupDir, dst)
		}

		return "", fmt.Errorf("ステージ済みのスキル %q の有効化: %w", replacement.Name, err)
	}

	return backupDir, nil
}

func tempPath(parentDir, pattern string) (string, error) {
	path, err := os.MkdirTemp(parentDir, pattern)
	if err != nil {
		return "", err
	}

	if err := os.Remove(path); err != nil {
		return "", err
	}

	return path, nil
}

func copyDir(src fs.FS, dst string) error {
	return fs.WalkDir(src, ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		target := filepath.Join(dst, filepath.FromSlash(rel))

		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case !d.Type().IsRegular():
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return err
		}

		data, err := fs.ReadFile(src, rel)
		if err != nil {
			return err
		}

		return os.WriteFile(target, data, info.Mode().Perm())
	})
}
