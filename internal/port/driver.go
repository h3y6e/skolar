package port

import (
	"context"
	"strconv"

	"github.com/h3y6e/skolar/internal/domain"
)

// SkillService はスキルディレクトリのスキルを管理する
type SkillService interface {
	Add(ctx context.Context, req AddRequest) error
	List(ctx context.Context) ([]domain.Record, error)
	PlanUpdate(ctx context.Context, req UpdateRequest) (UpdatePlan, error)
	ApplyUpdate(ctx context.Context, candidates []domain.UpdateCandidate) error
	Verify(ctx context.Context, skills []string) ([]domain.VerifyResult, error)
	Remove(ctx context.Context, req RemoveRequest) error
}

// AddRequest はソースからスキルを追加する要求である
type AddRequest struct {
	Source string
	// Skills はインストールするスキルのパターンで、空なら既定のスキルをインストールする
	Skills []string
	// Status は進捗を 1 行で表示する
	Status func(string)
	// Confirm はインストールする計画を受け取り、インストールを続けるかを返す
	Confirm func([]Install) (bool, error)
}

// Install は add がインストールするスキル 1 つである
type Install struct {
	Name string
	// Overwrite は既存のスキルを上書きすることを示す
	Overwrite bool
}

// UpdateRequest は更新を確認する要求である
type UpdateRequest struct {
	// Source は空でなければ、このソースからインストールしたスキルだけを確認する
	Source string
	Skills []string
	// Progress は取得済みのソースの数と総数を受け取る
	Progress func(n, total int)
}

// UpdatePlan は更新の確認結果である
type UpdatePlan struct {
	// Installed は確認の対象になったインストール済みのスキルがあったかを示す
	Installed  bool
	Candidates []domain.UpdateCandidate
	// Diffs は適用できる候補の変更量で、Candidates と同じ添字を使う
	Diffs   map[int]domain.Stat
	Skipped []domain.SkippedEntry
}

// RemoveRequest はスキルを削除する要求である
type RemoveRequest struct {
	Patterns []string
	// Confirm は削除するスキルの名前を受け取り、削除を続けるかを返す
	Confirm func(names []string) (bool, error)
}

// SkillNotFoundError はパターンに一致するインストール済みのスキルがないことを表す
type SkillNotFoundError struct {
	Pattern string
}

func (e *SkillNotFoundError) Error() string {
	return "スキル " + strconv.Quote(e.Pattern) + " が見つかりません"
}
