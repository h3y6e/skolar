package domain

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// File はスキルのファイル 1 つである
type File struct {
	Path string
	Mode fs.FileMode
	Data []byte
}

// VercelFiles は vercel-labs/skills がスキル fsys からインストールするファイルを返す。モードを保ち、
// リポジトリ内のファイルやディレクトリへのリンクはその内容として扱い、除外対象のファイルと
// リポジトリの外へ向かうリンクは含めない
func VercelFiles(fsys fs.FS) ([]File, error) {
	var files []File

	err := walkSkill(fsys, true, func(f File) error {
		files = append(files, f)
		return nil
	})

	return files, err
}

// InstalledFiles はインストール済みのスキル fsys の通常ファイルの内容をパスごとに返す
func InstalledFiles(fsys fs.FS) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := walkSkill(fsys, false, func(f File) error {
		files[f.Path] = f.Data
		return nil
	})

	return files, err
}

func walkSkill(src fs.FS, vercel bool, file func(File) error) error {
	info, err := fs.Stat(src, ".")
	if err != nil {
		return err
	}

	if !info.IsDir() {
		return errors.New("スキルがディレクトリではありません")
	}

	return walkTree(src, ".", vercel, []fs.FileInfo{info}, file)
}

func walkTree(src fs.FS, root string, vercel bool, followed []fs.FileInfo, file func(File) error) error {
	return fs.WalkDir(src, root, func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !filepath.IsLocal(filepath.FromSlash(rel)) {
			return fmt.Errorf("%q はローカルのパスではありません", rel)
		}

		if excluded(d, vercel) {
			if d.IsDir() {
				return fs.SkipDir
			}

			return nil
		}

		if d.IsDir() {
			return nil
		}

		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}

			data, err := fs.ReadFile(src, rel)
			if err != nil {
				return err
			}

			return file(File{rel, info.Mode().Perm(), data})
		}

		if !vercel || d.Type()&fs.ModeSymlink == 0 {
			return nil
		}

		return followLink(src, rel, followed, file)
	})
}

// followLink は vercel-labs/skills と同じくリポジトリ内へのリンクをリンク先の内容として読む。
// ディレクトリへのリンクはそのディレクトリとしてたどり、たどり中のディレクトリへ戻るリンクで止まる。
// リポジトリの外へ向かうリンクと壊れたリンクは含めない
func followLink(src fs.FS, rel string, followed []fs.FileInfo, file func(File) error) error {
	info, err := fs.Stat(src, rel)
	if err == nil && info.IsDir() {
		if slices.ContainsFunc(followed, func(f fs.FileInfo) bool { return os.SameFile(f, info) }) {
			return nil
		}

		return walkTree(src, rel, true, append(slices.Clip(followed), info), file)
	}

	if err == nil && info.Mode().IsRegular() {
		data, err := fs.ReadFile(src, rel)
		if err != nil {
			return err
		}

		return file(File{rel, info.Mode().Perm(), data})
	}

	return nil
}

func excluded(d fs.DirEntry, vercel bool) bool {
	if d.IsDir() {
		return d.Name() == ".git" || vercel && (d.Name() == "__pycache__" || d.Name() == "__pypackages__")
	}

	return vercel && d.Name() == "metadata.json"
}
