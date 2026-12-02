// Package lock は vercel-labs/skills と共有するロックファイル skills-lock.json を読み書きする
package lock

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// FileName は標準のロックファイル名である (vercel-labs/skills と互換)
const FileName = "skills-lock.json"

// DefaultDir はロックファイルが記録するスキルディレクトリである
const DefaultDir = ".agents/skills"

// Version は skolar が書くロックファイルのバージョンである。vercel-labs/skills v1.10.0 の v2 で、
// computedHash の計算方式が v1 と異なる
const Version = 2

// File はロックファイルの内容を表す
type File struct {
	Version int
	Skills  map[string]Entry
}

// SourceType はスキルのインストール元リポジトリの種類である
type SourceType string

// vercel-labs/skills が記録するソースの種類
const (
	SourceGitHub SourceType = "github"
	SourceGitLab SourceType = "gitlab"
	SourceGit    SourceType = "git"
	SourceLocal  SourceType = "local"
)

// Supported はこのソースの種類のスキルを clone して更新できるかを返す
func (t SourceType) Supported() bool {
	return t == SourceGitHub || t == SourceGitLab || t == SourceGit || t == SourceLocal
}

// Entry はロックファイル内の単一のスキルを表す
type Entry struct {
	Source     string
	Ref        string
	SourceType SourceType
	SkillPath  string
	// SkillName は vercel-labs/skills の add --rename で別名でインストールしたスキルの
	// ソースでの名前である。キーはインストールした名前になる
	SkillName string
	// Commit はスキルの内容を取得した git のコミットである。vercel-labs/skills の install は
	// ref の先端でなくこのコミットから復元する
	Commit       string
	ComputedHash string
	// Extra は skolar が扱わないフィールドである。vercel-labs/skills が書いたものを
	// そのまま書き戻す
	Extra map[string]any
}

// UpstreamName はキー installed でインストールされたスキルのソースでの名前を返す
func (e Entry) UpstreamName(installed string) string {
	return cmp.Or(e.SkillName, installed)
}

var knownFields = []string{"source", "ref", "sourceType", "skillPath", "skillName", "commit", "computedHash"}

// UnmarshalJSON はエントリを読み、skolar が扱わないフィールドを Extra に残す
func (e *Entry) UnmarshalJSON(data []byte) error {
	var fields map[string]any
	if err := decode(data, &fields); err != nil {
		return err
	}

	for _, key := range knownFields {
		if v, ok := fields[key]; ok {
			if _, isString := v.(string); !isString {
				return fmt.Errorf("%s が文字列ではありません", key)
			}
		}
	}

	str := func(key string) string { v, _ := fields[key].(string); return v }

	*e = Entry{
		Source:       str("source"),
		Ref:          str("ref"),
		SourceType:   SourceType(str("sourceType")),
		SkillPath:    str("skillPath"),
		SkillName:    str("skillName"),
		Commit:       str("commit"),
		ComputedHash: str("computedHash"),
	}

	maps.DeleteFunc(fields, func(key string, _ any) bool { return slices.Contains(knownFields, key) })

	if len(fields) > 0 {
		e.Extra = fields
	}

	return nil
}

func (e Entry) fields() map[string]any {
	fields := maps.Clone(e.Extra)
	if fields == nil {
		fields = map[string]any{}
	}

	fields["source"] = e.Source
	fields["sourceType"] = e.SourceType
	fields["computedHash"] = e.ComputedHash

	for key, value := range map[string]string{"ref": e.Ref, "skillPath": e.SkillPath, "skillName": e.SkillName, "commit": e.Commit} {
		if value != "" {
			fields[key] = value
		}
	}

	return fields
}

func decode(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()

	if err := d.Decode(v); err != nil {
		return err
	}

	if d.More() {
		return errors.New("JSON の値の後にデータがあります")
	}

	return nil
}

// ReadFile は path のロックファイルを読む。v1 の computedHash は移行していない
func ReadFile(path string) (File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return File{}, fmt.Errorf("ロックファイル %q の読み取り: %w", path, err)
	}

	var raw struct {
		Version *int             `json:"version"`
		Skills  map[string]Entry `json:"skills"`
	}
	if err := decode(data, &raw); err != nil {
		return File{}, fmt.Errorf("ロックファイル %q のデコード: %w", path, err)
	}

	switch {
	case raw.Version == nil || raw.Skills == nil:
		return File{}, fmt.Errorf("ロックファイル %q に version と skills がありません", path)
	case *raw.Version != 1 && *raw.Version != Version:
		return File{}, fmt.Errorf("ロックファイル %q のバージョン %d には対応していません (%d まで)", path, *raw.Version, Version)
	}

	for name, e := range raw.Skills {
		if isLocalPath(e) && !filepath.IsAbs(e.Source) {
			e.Source = filepath.Join(filepath.Dir(path), filepath.FromSlash(e.Source))
			raw.Skills[name] = e
		}
	}

	return File{Version: *raw.Version, Skills: raw.Skills}, nil
}

// isLocalPath は、file:// の URL ではなくパスで記録されたローカルのソースかを返す。
// skolar は以前 file:// を local として記録していた
func isLocalPath(e Entry) bool {
	return e.SourceType == SourceLocal && !strings.Contains(e.Source, "://")
}

// portableSource は vercel-labs/skills と同じくローカルのソースをロックファイルからの
// 相対パスにする。ReadFile は絶対パスに戻す
func portableSource(source, lockDir string) string {
	abs, err := filepath.Abs(lockDir)
	if err != nil {
		return filepath.ToSlash(source)
	}

	rel, err := filepath.Rel(abs, source)
	switch {
	case err != nil:
		return filepath.ToSlash(source)
	case rel == ".":
		return "."
	case rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)):
		return filepath.ToSlash(rel)
	}

	return "./" + filepath.ToSlash(rel)
}

// WriteFile はロックファイルを vercel-labs/skills と同じ形でアトミックに書き込む。
// キーはすべての階層でソートし、path がリンクならリンク先を置き換える
func WriteFile(path string, file File) error {
	skills := make(map[string]any, len(file.Skills))
	for name, e := range file.Skills {
		if isLocalPath(e) {
			e.Source = portableSource(e.Source, filepath.Dir(path))
		}

		skills[name] = e.fields()
	}

	var buf bytes.Buffer

	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")

	if err := enc.Encode(map[string]any{"version": file.Version, "skills": skills}); err != nil {
		return fmt.Errorf("ロックファイル %q のエンコード: %w", path, err)
	}

	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		target = path
	}

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("ロックファイル %q の親ディレクトリの作成: %w", path, err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(target), ".skills-lock-*.json")
	if err != nil {
		return fmt.Errorf("%q の一時ロックファイルの作成: %w", path, err)
	}

	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if err := tmp.Chmod(0o644); err != nil {
		return errors.Join(fmt.Errorf("%q の一時ロックファイルの chmod: %w", path, err), tmp.Close())
	}

	if _, err := tmp.Write(buf.Bytes()); err != nil {
		return errors.Join(fmt.Errorf("%q の一時ロックファイルの書き込み: %w", path, err), tmp.Close())
	}

	if err := tmp.Close(); err != nil {
		return fmt.Errorf("%q の一時ロックファイルのクローズ: %w", path, err)
	}

	if err := os.Rename(tmpName, target); err != nil {
		return fmt.Errorf("ロックファイル %q の置換: %w", path, err)
	}

	return nil
}

// Layout はインストール済みスキルとロックファイルのディレクトリ構造を表す
type Layout struct {
	Dir string
}

// NewLayout はスキルディレクトリ skillsDir のレイアウトを返す
func NewLayout(skillsDir string) Layout {
	return Layout{Dir: filepath.Clean(skillsDir)}
}

// LockPath はロックファイルのパスを返す。絶対パスのスキルディレクトリなら二階層上
// (.agents/skills ではプロジェクトルート)、相対パスなら
// 作業ディレクトリである
func (l Layout) LockPath() string {
	if filepath.IsAbs(l.Dir) {
		return filepath.Join(filepath.Dir(filepath.Dir(l.Dir)), FileName)
	}

	return FileName
}

// SkillDir はインストール済みスキル name のディレクトリを返す
func (l Layout) SkillDir(name string) string {
	return filepath.Join(l.Dir, name)
}

// FilePath は skillsDir のロックファイルのパスを返す
func FilePath(skillsDir string) string {
	return NewLayout(skillsDir).LockPath()
}

// UsesLockfile はロックファイルがこのレイアウトのディレクトリを記録するかを返す。
// これが成り立つのはロックファイルの隣にある DefaultDir だけである
func (l Layout) UsesLockfile() bool {
	rel, err := filepath.Rel(filepath.Dir(l.LockPath()), filepath.Clean(l.Dir))
	return err == nil && rel == filepath.Clean(DefaultDir)
}

// ReadLockFile はレイアウトのロックファイルを読む。レイアウトがロックファイルを
// 使わない場合やまだ存在しない場合は空のものを返す
func (l Layout) ReadLockFile() (File, error) {
	if !l.UsesLockfile() {
		return File{Version: Version, Skills: map[string]Entry{}}, nil
	}

	f, err := ReadFile(l.LockPath())
	if errors.Is(err, os.ErrNotExist) {
		return File{Version: Version, Skills: map[string]Entry{}}, nil
	}

	return f, err
}

// Entries はロックファイルがこのレイアウトのディレクトリを記録している場合に
// そのスキルを返し、そうでなければ何も返さない
func (l Layout) Entries(f File) map[string]Entry {
	if !l.UsesLockfile() {
		return map[string]Entry{}
	}

	return f.Skills
}
