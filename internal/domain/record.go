// Package domain はエージェントスキルとその記録を表す型と、インフラに依存しない規則をまとめる
package domain

import (
	"io/fs"
	"strings"
)

// SourceType はスキルのインストール元リポジトリの種類である
type SourceType string

// skolar が扱うソースの種類。vercel-labs/skills が記録するものと同じである
const (
	SourceGitHub SourceType = "github"
	SourceGitLab SourceType = "gitlab"
	SourceGit    SourceType = "git"
	SourceLocal  SourceType = "local"
)

// Supported はこのソースの種類のスキルを取得して更新できるかを返す
func (t SourceType) Supported() bool {
	return t == SourceGitHub || t == SourceGitLab || t == SourceGit || t == SourceLocal
}

// Source はスキルの出どころである
type Source struct {
	Type SourceType
	// Repo は記録されたソースである。GitHub と GitLab は "owner/repo"、git は URL、local はパス
	Repo string
	// Ref は追従または固定する ref で、空なら上流の既定である
	Ref string
	// Resolved はインストールした内容を取得した ref で、gh skill が github-ref に記録する
	Resolved string
	// Commit はインストールした内容を取得したコミットである
	Commit string
	// Path はスキルのリポジトリからの相対ディレクトリで、記録がなければ空である
	Path string
	// ID はインストール時の上流リポジトリの ID で、別のリポジトリから更新しないために照合する
	ID string
}

// Input は記録どおりにスキルを取り込む add の引数を返す
func (s Source) Input() string {
	repo := s.Repo
	if s.Type == SourceGitLab && !strings.Contains(repo, "://") {
		repo = "https://gitlab.com/" + repo
	}

	return FormatSourceInput(repo, s.Ref)
}

// Record はインストール済みスキル 1 つの記録である
type Record struct {
	// Name はインストールしたディレクトリ名である
	Name string
	// Upstream はソースでのスキル名で、別名でインストールしたときに Name と異なる
	Upstream string
	Source   Source
	// Pinned は Source.Ref に固定され、更新しないスキルを示す
	Pinned bool
	// Integrity は内容の検証に使う記録である。nil は追跡しないローカルのスキルを表す
	Integrity Integrity
	// Invalid は記録が壊れていて更新も検証もできない理由である
	Invalid string
	// Extra は記録したストアが扱わないフィールドで、書き戻すときに残す
	Extra map[string]any
}

// Snapshot は上流のリポジトリのある時点の内容である
type Snapshot struct {
	// Ref は解決した完全修飾の ref で、ブランチにもタグにも一致しなければコミット SHA である
	Ref string
	// Commit は Ref が指すコミットである
	Commit string
	// FS はリポジトリを保存されたとおりに読む。スキルの探索に使う
	FS fs.FS
	// Content はリポジトリからの相対ディレクトリ dir のスキルをインストールされる形で返す
	Content func(dir string) (fs.FS, error)
	// TreeSHA はリポジトリからの相対ディレクトリの git ツリー SHA を返す
	TreeSHA func(dir string) (string, error)
	// ID はリポジトリの ID を返す
	ID func() (string, error)
	// Direct は記録されたパスにあるスキルを、探索で見つからなくてもそのまま読むことを示す
	Direct bool
}
