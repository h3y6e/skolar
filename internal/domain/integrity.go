package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"maps"
	"slices"
)

// Integrity は記録したスキルの内容を検証するための値である
type Integrity interface {
	// String は記録した値である
	String() string
	// Rev は記録した内容を上流から直接取得するリビジョンで、なければ空である
	Rev() string
	// Sum はスナップショットのディレクトリ dir にあるスキルについて同じ種類の値を計算する
	Sum(snap Snapshot, dir string) (Integrity, error)
	// Normalize は上流の内容 content を、installed と比べられるようインストール後の形にする
	Normalize(installed, content fs.FS) (fs.FS, error)
	// Verify は installed を記録と比べる。recorded は記録した上流の内容を返し、
	// オフラインで判定できないときだけ呼ぶ
	Verify(installed fs.FS, recorded func() (fs.FS, error)) Verification
}

// Verification はインストール済みスキルを記録と比べた結果である
type Verification struct {
	Status VerifyStatus
	// Files は記録と異なるファイルのパスである
	Files  []string
	Reason string
}

func unverifiable(err error) Verification {
	return Verification{Status: VerifyUnverifiable, Reason: err.Error()}
}

func compare(want, installed fs.FS) Verification {
	files, err := ChangedFiles(want, installed)
	switch {
	case err != nil:
		return unverifiable(err)
	case len(files) > 0:
		return Verification{Status: VerifyModified, Files: files}
	}

	return Verification{Status: VerifyVerified}
}

// ContentHash は vercel-labs/skills がロックファイルに記録する computedHash である
type ContentHash string

func (h ContentHash) String() string { return string(h) }

// Rev は空を返す。computedHash からは上流の内容を特定できない
func (ContentHash) Rev() string { return "" }

// Sum は dir のスキルの computedHash を計算する
func (ContentHash) Sum(snap Snapshot, dir string) (Integrity, error) {
	sub, err := Sub(snap.FS, dir)
	if err != nil {
		return nil, err
	}

	h, err := ComputeHash(sub)

	return ContentHash(h), err
}

// Normalize は content をそのまま返す。computedHash はスキルの内容に書き込まれない
func (ContentHash) Normalize(_, content fs.FS) (fs.FS, error) { return content, nil }

// Verify はインストール済みのスキルのハッシュを計算し直し、異なる場合は上流が記録と同じハッシュを
// 保っていればファイル単位で比べる
func (h ContentHash) Verify(installed fs.FS, recorded func() (fs.FS, error)) Verification {
	got, err := ComputeHash(installed)
	switch {
	case err != nil:
		return unverifiable(err)
	case got == string(h):
		return Verification{Status: VerifyVerified}
	}

	up, err := recorded()
	if err != nil {
		return unverifiable(err)
	}

	if want, err := ComputeHash(up); err != nil {
		return unverifiable(err)
	} else if want != string(h) {
		return Verification{Status: VerifyUnverifiable, Reason: "インストール後に上流が変更されました"}
	}

	return compare(up, installed)
}

// TreeSHA は gh skill がスキルのメタデータに記録する上流のディレクトリの git ツリー SHA である
type TreeSHA string

func (t TreeSHA) String() string { return string(t) }

// Rev はツリー SHA で、上流からそのまま取得できる
func (t TreeSHA) Rev() string { return string(t) }

// Sum は dir の git ツリー SHA を返す
func (TreeSHA) Sum(snap Snapshot, dir string) (Integrity, error) {
	sha, err := snap.TreeSHA(dir)

	return TreeSHA(sha), err
}

// Normalize はインストール済みの SKILL.md にあるソースのメタデータを content の SKILL.md に注入する
func (TreeSHA) Normalize(installed, content fs.FS) (fs.FS, error) {
	data, err := fs.ReadFile(installed, "SKILL.md")
	if err != nil {
		return nil, err
	}

	meta, err := ParseSourceMetadata(string(data))
	if err != nil {
		return nil, err
	}

	return WithMetadata(content, meta)
}

// Verify は記録したツリーにインストール済みのメタデータを注入したものとインストール済みのスキルを比べる
func (t TreeSHA) Verify(installed fs.FS, recorded func() (fs.FS, error)) Verification {
	if t == "" {
		return Verification{Status: VerifyUnverifiable, Reason: "ツリー SHA が記録されていません"}
	}

	tree, err := recorded()
	if err != nil {
		return unverifiable(err)
	}

	want, err := t.Normalize(installed, tree)
	if err != nil {
		return unverifiable(err)
	}

	return compare(want, installed)
}

// ChangedFiles は want と got で内容が異なるか片方にしかない通常ファイルのパスを返す
func ChangedFiles(want, got fs.FS) ([]string, error) {
	wantFiles, gotFiles, err := readBoth(want, got)
	if err != nil {
		return nil, err
	}

	return changedFiles(wantFiles, gotFiles), nil
}

func readBoth(want, got fs.FS) (map[string][]byte, map[string][]byte, error) {
	wantFiles, err := InstalledFiles(want)
	if err != nil {
		return nil, nil, err
	}

	gotFiles, err := InstalledFiles(got)

	return wantFiles, gotFiles, err
}

func changedFiles(want, got map[string][]byte) []string {
	var diff []string

	for path, data := range want {
		if other, ok := got[path]; !ok || !bytes.Equal(data, other) {
			diff = append(diff, path)
		}
	}

	for path := range got {
		if _, ok := want[path]; !ok {
			diff = append(diff, path)
		}
	}

	slices.Sort(diff)

	return diff
}

// FileHashes は microsoft/apm が apm.lock.yaml の deployed_file_hashes に記録するファイルごとの
// "sha256:<hex>" で、キーはスキルのディレクトリからの相対パスである
type FileHashes map[string]string

// String はパスと値を並べたものの SHA-256 の 16 進表記である
func (h FileHashes) String() string {
	sum := sha256.New()
	for _, p := range slices.Sorted(maps.Keys(h)) {
		_, _ = fmt.Fprintf(sum, "%s\x00%s\n", p, h[p])
	}

	return hex.EncodeToString(sum.Sum(nil))
}

// Rev は空を返す。ファイルのハッシュからは上流の内容を特定できない
func (FileHashes) Rev() string { return "" }

// Sum は dir のスキルをインストールされる形で読み、ファイルごとのハッシュを計算する
func (FileHashes) Sum(snap Snapshot, dir string) (Integrity, error) {
	content, err := snap.Content(dir)
	if err != nil {
		return nil, err
	}

	files, err := InstalledFiles(content)
	if err != nil {
		return nil, err
	}

	h := FileHashes{}
	for p, data := range files {
		h[p] = fileHash(data)
	}

	return h, nil
}

// Normalize は content をそのまま返す。ハッシュはスキルの内容に書き込まれない
func (FileHashes) Normalize(_, content fs.FS) (fs.FS, error) { return content, nil }

// Verify はインストール済みのファイルのハッシュをオフラインで記録と比べる。記録にないファイルも変更として報告する
func (h FileHashes) Verify(installed fs.FS, _ func() (fs.FS, error)) Verification {
	if len(h) == 0 {
		return Verification{Status: VerifyUnverifiable, Reason: "ファイルのハッシュが記録されていません"}
	}

	files, err := InstalledFiles(installed)
	if err != nil {
		return unverifiable(err)
	}

	var changed []string

	for p, want := range h {
		if data, ok := files[p]; !ok || fileHash(data) != want {
			changed = append(changed, p)
		}
	}

	for p := range files {
		if _, ok := h[p]; !ok {
			changed = append(changed, p)
		}
	}

	if len(changed) > 0 {
		slices.Sort(changed)
		return Verification{Status: VerifyModified, Files: changed}
	}

	return Verification{Status: VerifyVerified}
}

// fileHash は apm と同じく、NUL を含まないファイルは CRLF を LF にしてからハッシュする
func fileHash(data []byte) string {
	if !bytes.Contains(data, []byte{0}) {
		data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	}

	sum := sha256.Sum256(data)

	return "sha256:" + hex.EncodeToString(sum[:])
}
