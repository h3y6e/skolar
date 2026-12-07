package cmd

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/h3y6e/skolar/internal/domain"
	"github.com/spf13/cobra"
)

type listEntryJSON struct {
	SkillName            string            `json:"skillName"`
	Source               string            `json:"source"`
	Ref                  string            `json:"ref,omitempty"`
	SourceType           domain.SourceType `json:"sourceType"`
	ComputedHash         string            `json:"computedHash"`
	addArg, installedRef string
}

type listOptions struct {
	dir  string
	json bool
}

func newListCmd(open Opener) *cobra.Command {
	var opts listOptions

	c := &cobra.Command{
		Use:         "list",
		Aliases:     []string{"ls"},
		Annotations: map[string]string{recordKey: "skills"},
		Short:       "インストール済みのスキルを一覧表示する",
		Args:        usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runList(cmd, open, opts)
		},
	}

	bindDirFlag(c, &opts.dir)
	c.Flags().BoolVar(&opts.json, "json", false, "結果を JSON 形式で出力する")

	return c
}

func runList(cmd *cobra.Command, open Opener, opts listOptions) (err error) {
	payload := []listEntryJSON{}

	if opts.json {
		defer func() { err = writeRecord(cmd.OutOrStdout(), cmd.Annotations[recordKey], payload, err) }()
	}

	svc, closeFn := open(opts.dir)
	defer func() { _ = closeFn() }()

	records, err := svc.List(cmd.Context())
	if err != nil {
		return err
	}

	for _, r := range records {
		e := listEntryJSON{
			SkillName:    r.Name,
			Source:       r.Source.Repo,
			Ref:          cmp.Or(r.Source.Resolved, r.Source.Ref),
			SourceType:   r.Source.Type,
			addArg:       r.Source.Input(),
			installedRef: shortRef(r.Source.Resolved),
		}
		if r.Integrity != nil {
			e.ComputedHash = r.Integrity.String()
		}

		payload = append(payload, e)
	}

	slices.SortFunc(payload, func(a, b listEntryJSON) int {
		return cmp.Compare(a.SkillName, b.SkillName)
	})

	if opts.json {
		return nil
	}

	if len(payload) == 0 {
		fmt.Fprintln(cmd.ErrOrStderr(), "インストール済みのスキルがありません")
		return nil
	}

	tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	for _, e := range payload {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", e.SkillName, e.addArg, e.installedRef, shortHash(e.ComputedHash))
	}

	return tw.Flush()
}

func shortRef(ref string) string {
	for _, prefix := range []string{"refs/heads/", "refs/tags/"} {
		if name, ok := strings.CutPrefix(ref, prefix); ok {
			return name
		}
	}

	return shortHash(ref)
}
