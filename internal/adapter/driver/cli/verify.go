package cli

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/h3y6e/skolar/internal/domain"
	"github.com/spf13/cobra"
)

type verifyOptions struct {
	dir    string
	skills []string
	json   bool
}

func newVerifyCmd(open Opener) *cobra.Command {
	var opts verifyOptions

	c := &cobra.Command{
		Use:   "verify",
		Short: "インストール済みのスキルを記録と照合する",
		Long: `インストール済みのスキルを記録と照合する

変更されたスキルは記録と異なるファイルも表示する

スキルが変更されているか検証できない場合は終了ステータス 1 で終了する`,
		Annotations: map[string]string{recordKey: "results"},
		Args:        usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runVerify(cmd, open, opts)
		},
	}

	bindSkillFlag(c, &opts.skills, "これらのスキルだけを検証する")
	bindDirFlag(c, &opts.dir)
	c.Flags().BoolVar(&opts.json, "json", false, "結果を JSON 形式で出力する")

	return c
}

func runVerify(cmd *cobra.Command, open Opener, opts verifyOptions) (err error) {
	results := []domain.VerifyResult{}

	if opts.json {
		defer func() { err = writeRecord(cmd.OutOrStdout(), cmd.Annotations[recordKey], results, err) }()
	}

	svc, closeFn := open(opts.dir)
	defer func() { _ = closeFn() }()

	all, err := svc.Verify(cmd.Context(), opts.skills)
	if err != nil {
		return err
	}

	var failed []domain.VerifyResult

	for _, r := range all {
		results = append(results, r)
		if !opts.json {
			renderVerifyResult(cmd.OutOrStdout(), r)
		}

		if r.Status == domain.VerifyModified || r.Status == domain.VerifyUnverifiable {
			failed = append(failed, r)
		}
	}

	if len(results) == 0 && !opts.json {
		fmt.Fprintln(cmd.ErrOrStderr(), "検証するインストール済みのスキルがありません")
	}

	return verifyFailed(failed, filepath.Clean(opts.dir))
}

var verifyLabels = map[domain.VerifyStatus]string{
	domain.VerifyVerified:     "検証済み",
	domain.VerifyModified:     "変更あり",
	domain.VerifyUnverifiable: "検証不能",
	domain.VerifyLocal:        "ローカル",
}

func renderVerifyResult(w io.Writer, r domain.VerifyResult) {
	label := verifyLabels[r.Status]

	switch {
	case len(r.Files) > 0:
		fmt.Fprintf(w, "%s: %s (%s)\n", r.SkillName, label, strings.Join(r.Files, ", "))
	case r.Reason != "":
		fmt.Fprintf(w, "%s: %s (%s)\n", r.SkillName, label, r.Reason)
	default:
		fmt.Fprintf(w, "%s: %s\n", r.SkillName, label)
	}
}

func verifyFailed(failed []domain.VerifyResult, dir string) error {
	if len(failed) == 0 {
		return nil
	}

	names := make([]string, len(failed))
	for i, r := range failed {
		names[i] = r.SkillName
	}

	var fix string
	if i := slices.IndexFunc(failed, func(r domain.VerifyResult) bool { return r.Reinstall != "" }); i >= 0 {
		fix = fmt.Sprintf("skolar add %s -s %s --dir %s -y", failed[i].Reinstall, failed[i].SkillName, dir)
	} else if i := slices.IndexFunc(failed, func(r domain.VerifyResult) bool { return r.ManagedBy != "" }); i >= 0 {
		fix = fmt.Sprintf("%s の変更したファイルを退避してから %s install で復元してください", failed[i].SkillName, failed[i].ManagedBy)
	}

	return &cliError{
		code: codeVerifyFailed,
		err:  fmt.Errorf("%s を検証できませんでした", strings.Join(names, ", ")),
		fix:  fix,
	}
}
