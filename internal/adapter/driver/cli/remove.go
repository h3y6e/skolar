package cli

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/h3y6e/skolar/internal/domain"
	"github.com/h3y6e/skolar/internal/port"
	"github.com/spf13/cobra"
)

type removeOptions struct {
	dir    string
	dryRun bool
	yes    bool
}

func newRemoveCmd(open Opener) *cobra.Command {
	var opts removeOptions

	c := &cobra.Command{
		Use:     "remove <skill>...",
		Aliases: []string{"rm"},
		Short:   "インストール済みのスキルを削除する (破壊的)",
		Long: `インストール済みのスキルを削除する (破壊的)

'spec-*' のような glob でもインストール済みのスキルを指定できる`,
		Args: usageArgs(cobra.MatchAll(cobra.MinimumNArgs(1), func(_ *cobra.Command, args []string) error {
			return domain.CheckPatterns(args)
		})),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRemove(cmd, open, args, opts)
		},
	}

	bindDirFlag(c, &opts.dir)
	c.Flags().BoolVarP(&opts.yes, "yes", "y", false, "確認なしで削除する")
	c.Flags().BoolVar(&opts.dryRun, "dry-run", false, "削除されるディレクトリを表示する")

	return c
}

func runRemove(cmd *cobra.Command, open Opener, patterns []string, opts removeOptions) error {
	svc, closeFn := open(opts.dir)
	defer func() { _ = closeFn() }()

	dir := filepath.Clean(opts.dir)

	err := svc.Remove(cmd.Context(), port.RemoveRequest{
		Patterns: patterns,
		Confirm: func(names []string) (bool, error) {
			for _, name := range names {
				fmt.Fprintf(cmd.OutOrStdout(), "削除 %s\n", skillDir(dir, name))
			}

			if opts.dryRun {
				return false, nil
			}

			return true, approve(cmd, opts.yes, "これらのスキルを削除しますか?")
		},
	})
	if notFound, ok := errors.AsType[*port.SkillNotFoundError](err); ok {
		return &cliError{
			code: codeSkillNotFound,
			err:  fmt.Errorf("スキル %q が %q に見つかりません", notFound.Pattern, dir),
			fix:  "skolar list --dir " + dir,
		}
	}

	return err
}
