# skolar

プロジェクトで使う [Agent Skills](https://agentskills.io) を git リポジトリから取り込んで管理する。
[vercel-labs/skills](https://github.com/vercel-labs/skills) のロックファイルと [`gh skill`](https://cli.github.com/manual/gh_skill) のメタデータを読み書きし、[microsoft/apm](https://github.com/microsoft/apm) のロックファイルを読む。

![skolar は vercel-labs/skills のロックファイルと gh skill のメタデータを読み書きし、apm のロックファイルを読む](docs/flow.svg)

## インストール

[mise](https://mise.en.dev) でインストール

```sh
mise use -g packslip:github.com/h3y6e/skolar
```

または `go install` でインストール

```sh
go install github.com/h3y6e/skolar@latest
```

または [Releases](https://github.com/h3y6e/skolar/releases) からバイナリをダウンロードする。

## 使い方

```sh
skolar add h3y6e/spec-skills                 # 最新リリース (なければデフォルトブランチ)
skolar add h3y6e/spec-skills#main            # ref を固定する
skolar add -s 'spec-*' h3y6e/spec-skills     # 一部のスキルだけ
skolar add -d dot_agents/exact_skills ...    # 別のディレクトリ（既定は .agents/skills）
skolar list
skolar update                                # 上流の変更を確認してから適用する
skolar verify                                # ディスク上のファイルを記録と照合する
skolar remove spec-plan
```

## 記録の形式

skolar はインストールしたスキルの取得元を記録し、update や verify に使う。記録先は次のどちらかになる。

- 通常は各スキルの `SKILL.md` に `gh skill` と同じ形式のメタデータとして書き込む
- `skills-lock.json` のあるプロジェクトの `.agents/skills` では、vercel-labs/skills と同じロックファイルに書き込む

microsoft/apm が `apm.lock.yaml` に記録したスキルは読むだけで、`apm.yml` も `apm.lock.yaml` も書き換えない。apm は 1 つのパッケージを `.agents/skills` や `.claude/skills` など複数のディレクトリに配置するので、skolar は `-d` で指定したディレクトリに配置されたスキルを扱う。

- list はそのスキルを apm の依存として表示する
- verify は `deployed_file_hashes` に記録されたハッシュとオフラインで照合する
- update は上流の変更を報告するが適用しない。更新には `apm update` を使う
- add と remove は apm が管理するスキルを拒否する

## 他のツールとの併用

### 互換性

![vercel-labs/skills、gh skill、apm と併用したときに skolar が通るケース](docs/compat.svg)

### ベンチマーク

![インストール済みスキルの更新に skolar、vercel-labs/skills、gh skill、apm がかかる時間](docs/bench.svg)

## ライセンス

[MIT](LICENSE)
