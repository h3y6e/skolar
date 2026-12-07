// Package port はサービスとアダプタの境界となるインターフェースを定める
package port

import (
	"context"
	"io/fs"

	"github.com/h3y6e/skolar/internal/domain"
)

// RecordReader はスキルディレクトリのインストールの記録を読む
type RecordReader interface {
	Load(ctx context.Context) ([]domain.Record, error)
}

// ManagedReader はほかのツールが管理する記録を読む。skolar はその記録のスキルを追加、更新、削除しない
type ManagedReader interface {
	RecordReader
	// ManagedBy は記録を管理するツールの名前を返す
	ManagedBy() string
}

// RecordWriter はインストールの記録を書く
type RecordWriter interface {
	RecordReader
	// Accepts は src から新しくインストールするスキルを記録できなければ理由を返す
	Accepts(src domain.Source) error
	// Sum はスナップショットのディレクトリ dir にあるスキルを記録するときの Integrity を計算する
	Sum(snap domain.Snapshot, dir string) (domain.Integrity, error)
	// Put は記録を追加または置き換える。インストールした内容はすでにワークスペースにある
	Put(ctx context.Context, rs []domain.Record) error
	// Delete は names の記録を削除する
	Delete(ctx context.Context, names []string) error
}

// Upstream はスキルのソースリポジトリを読む
type Upstream interface {
	// Latest は add の引数の形式のソース repo について、追従する ref の最新の内容を返す
	Latest(ctx context.Context, repo string) (domain.Snapshot, error)
	// Tree は repo のリビジョン revs の内容をインストールされる形で返す。取得できなかったものは
	// エラーをリビジョンごとに返す
	Tree(ctx context.Context, repo string, revs ...string) (map[string]fs.FS, map[string]error)
}

// Workspace はスキルディレクトリのインストール済みの内容を読み書きする
type Workspace interface {
	// Read はスキル name の内容を返す。name が "." ならスキルディレクトリそのものを返す
	Read(name string) (fs.FS, error)
	// Replace はスキルを名前ごとに srcs の内容で置き換える。commit は置き換えを確定し、
	// rollback は置き換え前に戻す。どちらか一方を必ず呼ぶ
	Replace(srcs map[string]fs.FS) (commit, rollback func() error, err error)
	// Remove はスキル name を削除する
	Remove(name string) error
}
