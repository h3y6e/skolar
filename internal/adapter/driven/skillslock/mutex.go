package skillslock

import (
	crand "crypto/rand"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"time"
)

// vercel-labs/skills の withFileLock と同じ値である。保持するのは読み取りと書き込みの間だけなので、
// staleAfter より古いミューテックスはクラッシュしたプロセスが残したものとみなす
const (
	acquireTimeout = 10 * time.Second
	staleAfter     = 5 * time.Second
)

// Update は vercel-labs/skills と同じ <path>.lock のミューテックスを取ってロックファイルを読み、
// fn が変更した内容を書き込む。ロックファイルがなければ空のものを渡す
func Update(path string, fn func(*File) error) error {
	unlock, err := acquire(path)
	if err != nil {
		return err
	}
	defer unlock()

	f, err := ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		f, err = File{Version: Version, Skills: map[string]Entry{}}, nil
	}

	if err != nil {
		return err
	}

	if err := fn(&f); err != nil {
		return err
	}

	return WriteFile(path, f)
}

func acquire(path string) (func(), error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	mutex := abs + ".lock"
	deadline := time.Now().Add(acquireTimeout)

	for {
		f, err := os.OpenFile(mutex, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = f.Close()

			return func() { _ = os.Remove(mutex) }, nil
		}

		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("ロックファイルのミューテックス %q の作成: %w", mutex, err)
		}

		if info, err := os.Stat(mutex); err == nil && time.Since(info.ModTime()) > staleAfter {
			breakStale(mutex, info)
			continue
		}

		if time.Now().After(deadline) {
			return nil, fmt.Errorf("ロックファイルは別のプロセスが使用中です (%s)", mutex)
		}

		time.Sleep(time.Duration(10+rand.IntN(15)) * time.Millisecond) //nolint:gosec // 待機をずらすためで暗号には使わない
	}
}

// breakStale は生きているミューテックスを消さずに古いものを消す。一意な名前へ移すので奪えるのは
// 一つの待機者だけで、その間に別の待機者が奪い新しい保持者が作ったものを移していたら元に戻す
func breakStale(mutex string, stale os.FileInfo) {
	claimed := fmt.Sprintf("%s.%d.%s.stale", mutex, os.Getpid(), crand.Text()[:12])
	if err := os.Rename(mutex, claimed); err != nil {
		return
	}

	if moved, err := os.Stat(claimed); err == nil && !moved.ModTime().Equal(stale.ModTime()) {
		_ = os.Link(claimed, mutex)
	}

	_ = os.Remove(claimed)
}
