// Package service はスキルの追加、一覧、更新、検証、削除を記録の形式によらずに行う
package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"

	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/port"
)

// Store はスキルディレクトリの記録の 1 つの形式である
type Store struct {
	Records port.RecordReader
	// Upstream はこの形式が記録するスキルのソースを読む
	Upstream port.Upstream
}

// Service は 1 つのスキルディレクトリのスキルを管理する
type Service struct {
	ws     port.Workspace
	stores []Store
}

var _ port.SkillService = (*Service)(nil)

// New は ws のスキルを stores の記録で管理するサービスを返す。同じ名前のスキルを複数の形式が
// 記録しているときは stores の先にあるものを採り、新しいスキルは受け付ける最初の形式で記録する
func New(ws port.Workspace, stores ...Store) *Service {
	return &Service{ws: ws, stores: stores}
}

type owned struct {
	domain.Record
	store int
}

func (s *Service) load(ctx context.Context) ([]owned, error) {
	var all []owned

	seen := map[string]bool{}

	for i, st := range s.stores {
		rs, err := st.Records.Load(ctx)
		if err != nil {
			return nil, err
		}

		for _, r := range rs {
			if !seen[r.Name] {
				seen[r.Name] = true
				all = append(all, owned{r, i})
			}
		}
	}

	slices.SortFunc(all, func(a, b owned) int { return cmp.Compare(a.Name, b.Name) })

	return all, nil
}

// List はインストール済みのスキルの記録を名前順に返す
func (s *Service) List(ctx context.Context) ([]domain.Record, error) {
	all, err := s.load(ctx)
	if err != nil {
		return nil, err
	}

	rs := make([]domain.Record, len(all))
	for i, o := range all {
		rs[i] = o.Record
	}

	return rs, nil
}

func (s *Service) exists(name string) bool {
	_, err := s.ws.Read(name)

	return err == nil
}

// install は srcs をワークスペースに置き、byStore の記録を各形式に書く。記録に失敗したら
// ワークスペースを元に戻す
func (s *Service) install(ctx context.Context, srcs map[string]fs.FS, byStore map[int][]domain.Record) error {
	commit, rollback, err := s.ws.Replace(srcs)
	if err != nil {
		return err
	}

	for _, i := range slices.Sorted(maps.Keys(byStore)) {
		w, ok := s.stores[i].Records.(port.RecordWriter)
		if !ok {
			return errors.Join(errors.New("読み取り専用の記録は書き換えられません"), rollback())
		}

		if err := w.Put(ctx, byStore[i]); err != nil {
			return errors.Join(err, rollback())
		}
	}

	return commit()
}

func (s *Service) writer(src domain.Source) (int, port.RecordWriter, error) {
	var first error

	for i, st := range s.stores {
		w, ok := st.Records.(port.RecordWriter)
		if !ok {
			continue
		}

		err := w.Accepts(src)
		if err == nil {
			return i, w, nil
		}

		first = cmp.Or(first, err)
	}

	if first == nil {
		first = fmt.Errorf("%s のソースを記録できる形式がありません", src.Type)
	}

	return 0, nil, first
}
