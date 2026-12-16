package cli

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/port"
	"github.com/spf13/cobra"
)

type updateOptions struct {
	dir    string
	skills []string
	dryRun bool
	yes    bool
	json   bool
}

func newUpdateCmd(open Opener) *cobra.Command {
	var opts updateOptions

	c := &cobra.Command{
		Use:   "update [source]",
		Short: "インストール済みのスキルをソースから更新する (破壊的)",
		Long: `インストール済みのスキルをソースから更新する (破壊的)

ソースごとに変更のあるスキルを一覧表示し、確認のうえでローカルの変更を上書きする

    M  上流で変更された。update が変更する行数とファイル数を併記する
    R  上流で移動した。update は移動に追従する
    D  上流で削除された。update は削除しないので skolar remove で削除する
    A  ソースの既定のスキルのうちインストールされていない数。--json では名前を出力する
    !  確認できなかった

最新のスキル、固定されたスキル、ローカルのスキルは最後に件数だけを表示する`,
		Annotations: map[string]string{recordKey: "results"},
		Args:        usageArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			source := ""
			if len(args) > 0 {
				source = args[0]
			}

			return runUpdate(cmd, open, source, opts)
		},
	}

	bindSkillFlag(c, &opts.skills, "これらのスキルだけを更新する")
	bindDirFlag(c, &opts.dir)
	c.Flags().BoolVarP(&opts.yes, "yes", "y", false, "確認なしで更新を適用する")
	c.Flags().BoolVar(&opts.dryRun, "dry-run", false, "変更内容を表示するだけで適用しない")
	c.Flags().BoolVar(&opts.json, "json", false, "結果を JSON 形式で出力する")

	return c
}

func runUpdate(cmd *cobra.Command, open Opener, source string, opts updateOptions) (err error) {
	results := []updateResult{}

	if opts.json {
		defer func() { err = writeRecord(cmd.OutOrStdout(), cmd.Annotations[recordKey], results, err) }()
	}

	svc, closeFn := open(opts.dir)
	defer func() { _ = closeFn() }()

	stderr := cmd.ErrOrStderr()

	plan, err := svc.PlanUpdate(cmd.Context(), port.UpdateRequest{Source: source, Skills: opts.skills, Progress: progress(stderr)})
	if err != nil {
		return err
	}

	if !plan.Installed {
		fmt.Fprintln(stderr, "更新するインストール済みのスキルがありません")
		return nil
	}

	printSkippedEntries(stderr, plan.Skipped)

	candidates := plan.Candidates
	if len(candidates) == 0 {
		fmt.Fprintln(stderr, "更新対象に一致するスキルがありません")
		return nil
	}

	results = newUpdateResults(plan)

	if !opts.json {
		renderPlan(cmd.OutOrStdout(), results)
		printHints(stderr, results, filepath.Clean(opts.dir))
	}

	apply, failed := partitionPlan(candidates)
	if opts.dryRun || len(apply) == 0 {
		return checkFailed(names(candidates, failed))
	}

	if err := approve(cmd, opts.yes, "これらの更新を適用しますか?"); err != nil {
		return err
	}

	if err := applyUpdates(cmd, svc, candidates, apply, results); err != nil {
		return err
	}

	if !opts.json {
		fmt.Fprintln(cmd.OutOrStdout(), appliedSummary(results))
	}

	return checkFailed(names(candidates, failed))
}

func newUpdateResults(plan port.UpdatePlan) []updateResult {
	results := make([]updateResult, len(plan.Candidates))
	for i, c := range plan.Candidates {
		results[i] = newUpdateResult(c)
		if d, ok := plan.Diffs[i]; ok {
			results[i].Diff = &diffStat{d.Added, d.Deleted, d.Files}
		}
	}

	return results
}

func applyUpdates(cmd *cobra.Command, svc port.SkillService, candidates []domain.UpdateCandidate, apply []int, results []updateResult) error {
	applied := make([]domain.UpdateCandidate, len(apply))
	for j, i := range apply {
		applied[j] = candidates[i]
	}

	if err := svc.ApplyUpdate(cmd.Context(), applied); err != nil {
		return err
	}

	for _, i := range apply {
		results[i].Applied = true
	}

	return nil
}

func progress(w io.Writer) func(n, total int) {
	show := status(w)

	return func(n, total int) {
		if n == total {
			show("")
			return
		}

		show(fmt.Sprintf("ソースを確認中: %d/%d", n, total))
	}
}

func partitionPlan(candidates []domain.UpdateCandidate) (apply, failed []int) {
	for i, c := range candidates {
		switch {
		case c.Status == domain.StatusCheckFailed:
			failed = append(failed, i)
		case c.Applicable():
			apply = append(apply, i)
		}
	}

	return apply, failed
}

func names(candidates []domain.UpdateCandidate, indexes []int) []string {
	out := make([]string, len(indexes))
	for j, i := range indexes {
		out[j] = candidates[i].SkillName
	}

	return out
}

var statusMarks = map[domain.Status]string{
	domain.StatusUpdateAvailable: "M",
	domain.StatusMoved:           "R",
	domain.StatusRemoved:         "D",
	domain.StatusCheckFailed:     "!",
}

func renderPlan(w io.Writer, results []updateResult) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	bySource := map[string][]updateResult{}
	counts := map[domain.Status]int{}

	for _, r := range results {
		if _, ok := statusMarks[r.Status]; ok || r.Status == domain.StatusNew {
			bySource[r.Source] = append(bySource[r.Source], r)
		} else {
			counts[r.Status]++
		}
	}

	for _, source := range slices.Sorted(maps.Keys(bySource)) {
		fmt.Fprintln(tw, source)

		news := 0

		for _, r := range bySource[source] {
			if r.Status == domain.StatusNew {
				news++
				continue
			}

			fmt.Fprintf(tw, "  %s\t%s\t%s\n", statusMarks[r.Status], r.SkillName, describe(r))
		}

		if news > 0 {
			fmt.Fprintf(tw, "  A\t%d 件が未インストール\n", news)
		}
	}

	_ = tw.Flush()

	var tally []string

	for _, s := range []struct {
		status domain.Status
		label  string
	}{{domain.StatusUpToDate, "最新"}, {domain.StatusPinned, "固定"}, {domain.StatusLocal, "ローカル"}} {
		if n := counts[s.status]; n > 0 {
			tally = append(tally, fmt.Sprintf("%s %d 件", s.label, n))
		}
	}

	if len(tally) > 0 {
		fmt.Fprintln(w, strings.Join(tally, ", "))
	}
}

func describe(r updateResult) string {
	switch r.Status {
	case domain.StatusMoved:
		moved := r.PreviousPath + " -> " + r.Path
		if r.ManagedBy != "" {
			return moved + "  " + r.ManagedBy + " が管理"
		}

		if r.Diff != nil && r.Diff.Files > 0 {
			moved += "  " + r.Diff.String()
		}

		return moved
	case domain.StatusRemoved:
		return "上流で削除"
	case domain.StatusCheckFailed:
		return strings.Join(strings.Fields(r.Reason), " ")
	case domain.StatusUpdateAvailable:
		if r.ManagedBy != "" {
			return shortHash(r.Commit) + " -> " + shortHash(r.LatestCommit) + "  " + r.ManagedBy + " が管理"
		}

		return r.Diff.String()
	case domain.StatusUpToDate, domain.StatusNew, domain.StatusPinned, domain.StatusLocal:
	}

	return ""
}

func printHints(w io.Writer, results []updateResult, dir string) {
	var removed []string

	reinstall := ""
	managed := map[string][]string{}

	for _, r := range results {
		if r.ManagedBy != "" && (r.Status == domain.StatusUpdateAvailable || r.Status == domain.StatusMoved || r.Status == domain.StatusRemoved) {
			managed[r.ManagedBy] = append(managed[r.ManagedBy], r.SkillName)
		}

		if r.Status == domain.StatusRemoved && r.ManagedBy == "" {
			removed = append(removed, r.SkillName)
		}

		if r.Status == domain.StatusNew {
			reinstall = cmp.Or(reinstall, r.reinstall)
		}
	}

	if len(removed) > 0 {
		fmt.Fprintf(w, "hint: 上流で削除されたスキルは skolar remove %s --dir %s で削除できます\n", strings.Join(removed, " "), dir)
	}

	for _, tool := range slices.Sorted(maps.Keys(managed)) {
		fmt.Fprintf(w, "hint: %s は %s が管理しているので skolar update は適用しません。%s update で更新してください\n", strings.Join(managed[tool], " "), tool, tool)
	}

	if reinstall != "" {
		fmt.Fprintf(w, "hint: 未インストールのスキルは skolar add %s -s <skill> --dir %s でインストールできます\n", reinstall, dir)
	}
}

func appliedSummary(results []updateResult) string {
	counts := map[domain.Status]int{}

	for _, r := range results {
		if r.Applied {
			counts[r.Status]++
		}
	}

	var parts []string
	if n := counts[domain.StatusUpdateAvailable]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d 件を更新", n))
	}

	if n := counts[domain.StatusMoved]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d 件を移動", n))
	}

	return strings.Join(parts, ", ")
}
