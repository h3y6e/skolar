package domain

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// Status はインストール済みスキルまたはインストールされていない上流スキルの
// 更新状態を表す
type Status string

// update が報告し、処理の対象とする状態
const (
	StatusUpToDate        Status = "up-to-date"
	StatusUpdateAvailable Status = "update-available"
	StatusMoved           Status = "moved"
	StatusRemoved         Status = "removed"
	StatusNew             Status = "new"
	StatusCheckFailed     Status = "check-failed"
	StatusPinned          Status = "pinned"
	StatusLocal           Status = "local"
)

// UpdateCandidate はインストール済みスキルまたはまだインストールされていない
// 上流スキル (StatusNew) の更新状態を表す
type UpdateCandidate struct {
	SkillName string
	// UpstreamName はソースでのスキル名で、インストールした名前 SkillName と異なることがある
	UpstreamName string
	Source       string
	Ref          string
	CurrentHash  string
	LatestHash   string
	Status       Status
	// Path はスキルが解決された上流のディレクトリで、リポジトリからの相対パスである。
	// 固定されたスキルは上流を解決しないので、記録されたディレクトリになる
	Path string
	// PreviousPath はインストール時に記録されたディレクトリで、上流で移動または
	// 削除されたスキルに使う
	PreviousPath string
	// Reinstall は StatusNew のスキルをインストールする add の引数である
	Reinstall string
	Reason    string
	// Record は更新を適用したときに書く記録である
	Record Record
	// Content は更新を適用したときにインストールする内容である
	Content fs.FS
	// LatestCommit は確認した上流のコミットである
	LatestCommit string
	// Manager は記録を書き換えられないスキルを管理しているツールの名前である
	Manager string
}

// Applicable は update がインストール済みのスキルを置き換えるかを返す
func (c UpdateCandidate) Applicable() bool {
	return c.Manager == "" && (c.Status == StatusUpdateAvailable || c.Status == StatusMoved)
}

// SkippedEntry は未対応のソース種別のためスキップした記録である
type SkippedEntry struct {
	SkillName  string
	SourceType SourceType
}

// ErrRemoved は記録したスキルが上流にないことを表す
var ErrRemoved = errors.New("上流で削除されました")

// Locate は記録 r のスキルを上流で探す。記録されたパスにある探索済みのスキルを優先し、
// snap.Direct なら探索で見つからなくても記録されたパスを読む。それ以外は同名の上流スキルが
// 1 つだけならそれに解決する
func Locate(r Record, snap Snapshot, upstream []DiscoveredSkill) (DiscoveredSkill, error) {
	recorded := r.Source.Path

	if snap.Direct {
		if mode, ok := lstat(snap.FS, recorded); ok && fs.ValidPath(recorded) && (!mode.IsDir() || HasSkillMD(snap.FS, recorded)) {
			return DiscoveredSkill{Name: r.Upstream, Path: recorded, FS: subFS(snap.FS, recorded)}, nil
		}
	}

	if i := slices.IndexFunc(upstream, func(s DiscoveredSkill) bool { return s.Path == recorded }); recorded != "" && i >= 0 {
		return upstream[i], nil
	}

	var named []DiscoveredSkill

	for _, s := range upstream {
		if s.Name == r.Upstream {
			named = append(named, s)
		}
	}

	switch len(named) {
	case 0:
		return DiscoveredSkill{}, ErrRemoved
	case 1:
		return named[0], nil
	}

	paths := make([]string, len(named))
	for i, s := range named {
		paths[i] = s.Path
	}

	return DiscoveredSkill{}, fmt.Errorf("上流に候補が複数あります: %s", strings.Join(paths, ", "))
}

// HasSkillMD はリポジトリのディレクトリ dir に SKILL.md があるかを返す
func HasSkillMD(repo fs.FS, dir string) bool {
	_, err := fs.Stat(repo, path.Join(dir, "SKILL.md"))

	return err == nil
}

// ChangeStatus は記録されたディレクトリ recorded のスキルが上流の current に解決されたときの状態と、
// 移動したなら移動前のディレクトリを返す
func ChangeStatus(recorded, current string, changed bool) (Status, string) {
	switch {
	case recorded != "" && recorded != current:
		return StatusMoved, recorded
	case changed:
		return StatusUpdateAvailable, ""
	default:
		return StatusUpToDate, ""
	}
}

// FilterCandidates は filter がインストールした名前かソースでの名前で選ぶ候補だけを返す。
// filter が空なら全件を返す
func FilterCandidates(candidates []UpdateCandidate, filter []string) []UpdateCandidate {
	if len(filter) == 0 {
		return candidates
	}

	var result []UpdateCandidate

	for _, c := range candidates {
		if Selected(filter, c.SkillName, c.UpstreamName) {
			result = append(result, c)
		}
	}

	return result
}

// FilterDiscoveredSkills は filter が選ぶスキルを返す。filter が空なら既定のスキルを返す。
// 同名のスキルが複数あれば最初のものを採る
func FilterDiscoveredSkills(skills []DiscoveredSkill, filter []string) []DiscoveredSkill {
	var result []DiscoveredSkill
	for _, s := range skills {
		if slices.ContainsFunc(result, func(r DiscoveredSkill) bool { return r.Name == s.Name }) {
			continue
		}

		if len(filter) == 0 && s.Default || Selected(filter, s.Name) {
			result = append(result, s)
		}
	}

	return result
}

// SortCandidates は候補を名前とソースの順に並べる
func SortCandidates(c []UpdateCandidate) {
	slices.SortFunc(c, func(a, b UpdateCandidate) int {
		return cmp.Or(cmp.Compare(a.SkillName, b.SkillName), cmp.Compare(a.Source, b.Source))
	})
}
