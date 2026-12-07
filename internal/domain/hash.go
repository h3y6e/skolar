package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"slices"
	"strings"
)

// ComputeHash は fsys のスキルについて vercel-labs/skills がロックファイル v2 の computedHash に
// 記録するハッシュを返す。インストーラが書くファイルをパスの UTF-8 のバイト順に並べ、
// パス NUL 長さ NUL 内容 の順で SHA-256 に入れる。NUL を含まないファイルは CRLF を LF にする
func ComputeHash(fsys fs.FS) (string, error) {
	files, err := VercelFiles(fsys)
	if err != nil {
		return "", fmt.Errorf("ハッシュの計算: %w", err)
	}

	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })

	h := sha256.New()

	for _, f := range files {
		data := f.Data
		if !bytes.Contains(data, []byte{0}) {
			data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		}

		_, _ = fmt.Fprintf(h, "%s\x00%d\x00", f.Path, len(data))
		_, _ = h.Write(data)
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}
