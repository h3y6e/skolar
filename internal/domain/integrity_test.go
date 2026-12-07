package domain_test

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/h3y6e/skolar/internal/domain"
)

func sha(data string) string {
	sum := sha256.Sum256([]byte(data))

	return "sha256:" + hex.EncodeToString(sum[:])
}

func TestFileHashesVerify(t *testing.T) {
	t.Parallel()

	recorded := domain.FileHashes{"SKILL.md": sha("# A\n"), "notes.txt": sha("one\ntwo\n")}

	for _, tc := range []struct {
		name      string
		installed fstest.MapFS
		want      domain.VerifyStatus
		files     []string
	}{
		{
			"インストール済みのファイルが記録と同じとき、検証は検証済みと報告する",
			fstest.MapFS{"SKILL.md": {Data: []byte("# A\n")}, "notes.txt": {Data: []byte("one\ntwo\n")}},
			domain.VerifyVerified, nil,
		},
		{
			"テキストファイルの改行が CRLF のとき、検証は apm と同じく LF にしてから比べる",
			fstest.MapFS{"SKILL.md": {Data: []byte("# A\n")}, "notes.txt": {Data: []byte("one\r\ntwo\r\n")}},
			domain.VerifyVerified, nil,
		},
		{
			"ファイルが変更、削除、追加されたとき、検証はそれらのファイルを変更ありと報告する",
			fstest.MapFS{"SKILL.md": {Data: []byte("# A edited\n")}, "extra.md": {Data: []byte("x\n")}},
			domain.VerifyModified,
			[]string{"SKILL.md", "extra.md", "notes.txt"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act
			got := recorded.Verify(tc.installed, func() (fs.FS, error) {
				t.Error("上流を取得した")
				return nil, nil
			})

			// Assert
			if got.Status != tc.want || !slices.Equal(got.Files, tc.files) {
				t.Errorf("Verify() = %+v, want %s %v", got, tc.want, tc.files)
			}
		})
	}

	t.Run("ハッシュの記録がないとき、検証は検証不能と報告する", func(t *testing.T) {
		t.Parallel()

		// Act
		got := domain.FileHashes{}.Verify(fstest.MapFS{"SKILL.md": {Data: []byte("# A\n")}}, nil)

		// Assert
		if got.Status != domain.VerifyUnverifiable {
			t.Errorf("Verify() = %+v, want unverifiable", got)
		}
	})
}

func TestFileHashesSum(t *testing.T) {
	t.Parallel()

	t.Run("上流のスキルが記録と同じ内容のとき、計算したハッシュは記録と一致する", func(t *testing.T) {
		t.Parallel()
		// Arrange
		content := fstest.MapFS{"SKILL.md": {Data: []byte("# A\n")}, "bin.dat": {Data: []byte("a\x00\r\n")}}
		snap := domain.Snapshot{Content: func(string) (fs.FS, error) { return content, nil }}
		recorded := domain.FileHashes{"SKILL.md": sha("# A\n"), "bin.dat": sha("a\x00\r\n")}

		// Act
		got, err := domain.FileHashes(nil).Sum(snap, "skills/a")

		// Assert
		if err != nil || got.String() != recorded.String() {
			t.Errorf("Sum() = %v, %v, want %v", got, err, recorded)
		}
	})
}
