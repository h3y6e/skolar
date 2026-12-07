package cli

import (
	"fmt"

	"github.com/h3y6e/skolar/internal/port"
	"github.com/spf13/cobra"
)

type addOptions struct {
	dir    string
	skills []string
	dryRun bool
	yes    bool
}

func newAddCmd(open Opener) *cobra.Command {
	var opts addOptions

	c := &cobra.Command{
		Use:   "add <source>",
		Short: "ソースリポジトリからスキルを追加する (上書き時は破壊的)",
		Long: `ソースリポジトリからスキルを追加する (上書き時は破壊的)

--skill を指定しない場合はソースの既定のスキルをインストールする。--skill を指定すると SKILL.md を持つ任意のディレクトリを対象にできる`,
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAdd(cmd, open, args[0], opts)
		},
	}

	c.Flags().BoolVar(&opts.dryRun, "dry-run", false, "インストールされるスキルを表示するだけでインストールしない")
	c.Flags().BoolVarP(&opts.yes, "yes", "y", false, "既存のスキルを確認なしで上書きする")
	bindSkillFlag(c, &opts.skills, "これらのスキルだけをインストールする")
	bindDirFlag(c, &opts.dir)

	return c
}

func runAdd(cmd *cobra.Command, open Opener, source string, opts addOptions) error {
	svc, closeFn := open(opts.dir)
	defer func() { _ = closeFn() }()

	return svc.Add(cmd.Context(), port.AddRequest{
		Source: source,
		Skills: opts.skills,
		Status: status(cmd.ErrOrStderr()),
		Confirm: func(plan []port.Install) (bool, error) {
			overwrite := false

			for _, in := range plan {
				action := "インストール"
				if in.Overwrite {
					action = "上書き"
					overwrite = true
				}

				fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", action, skillDir(opts.dir, in.Name))
			}

			if opts.dryRun {
				return false, nil
			}

			if overwrite {
				if err := approve(cmd, opts.yes, "既存のスキルを上書きしますか?"); err != nil {
					return false, err
				}
			}

			return true, nil
		},
	})
}
