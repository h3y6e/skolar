// Package skill はエージェントスキルの探索、インストール、更新確認、検証を行う
package skill

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/h3y6e/skolar/internal/lock"
)

// ComputeHash は fsys のスキルについて vercel-labs/skills がロックファイル v2 の computedHash に
// 記録するハッシュを返す。インストーラが書くファイルをパスの UTF-8 のバイト順に並べ、
// パス NUL 長さ NUL 内容 の順で SHA-256 に入れる。NUL を含まないファイルは CRLF を LF にする
func ComputeHash(fsys fs.FS) (string, error) {
	var files []skillFile

	err := walkSkill(fsys, vercelStyle, func(string) error { return nil }, func(f skillFile) error {
		files = append(files, f)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("ハッシュの計算: %w", err)
	}

	slices.SortFunc(files, func(a, b skillFile) int { return strings.Compare(a.path, b.path) })

	h := sha256.New()

	for _, f := range files {
		data := f.data
		if !bytes.Contains(data, []byte{0}) {
			data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		}

		_, _ = fmt.Fprintf(h, "%s\x00%d\x00", f.path, len(data))
		_, _ = h.Write(data)
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

// legacyHash はロックファイル v1 の computedHash を返す。通常ファイルのパスと内容を
// locale 順に並べた SHA-256 で、.git と node_modules は除く。v1 の移行で照合にだけ使う
func legacyHash(fsys fs.FS) (string, error) {
	var files []string

	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() && p != "." && (d.Name() == ".git" || d.Name() == "node_modules") {
			return fs.SkipDir
		}

		if d.Type().IsRegular() {
			files = append(files, p)
		}

		return nil
	})
	if err != nil {
		return "", fmt.Errorf("ハッシュの計算: %w", err)
	}

	slices.SortFunc(files, collate.New(language.Und).CompareString)

	h := sha256.New()

	for _, p := range files {
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return "", fmt.Errorf("ハッシュの計算: %w", err)
		}

		_, _ = io.WriteString(h, p)
		_, _ = h.Write(data)
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

// ReadLock はレイアウトのロックファイルを読み、v1 なら v2 に移行した内容を返す。書き込みはしない
func ReadLock(layout lock.Layout) (lock.File, error) {
	f, err := layout.ReadLockFile()
	if err == nil {
		migrate(layout, &f)
	}

	return f, err
}

// UpdateLock はレイアウトのロックファイルをミューテックスの中で読んで v2 に移行し、
// fn が変更した内容を書き込む
func UpdateLock(layout lock.Layout, fn func(*lock.File) error) error {
	return lock.Update(layout.LockPath(), func(f *lock.File) error {
		migrate(layout, f)
		return fn(f)
	})
}

// migrate は vercel-labs/skills v1.10.0 と同じく v1 のロックファイルを v2 にする。computedHash は
// インストール済みのスキルが v1 のハッシュと一致するときだけ v2 で計算し直し、それ以外は空にする。
// 手で変えられたファイルを信用しないためである
func migrate(layout lock.Layout, f *lock.File) {
	if f.Version != 1 {
		return
	}

	for name, e := range f.Skills {
		dir := os.DirFS(layout.SkillDir(name))

		v1, err := legacyHash(dir)
		if err != nil || e.ComputedHash == "" || v1 != e.ComputedHash {
			e.ComputedHash = ""
		} else if e.ComputedHash, err = ComputeHash(dir); err != nil {
			e.ComputedHash = ""
		}

		f.Skills[name] = e
	}

	f.Version = lock.Version
}
