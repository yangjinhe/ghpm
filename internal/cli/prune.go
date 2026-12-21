package cli

import (
	"fmt"
	"sort"

	"github.com/spf13/cobra"
)

func newPruneCmd() *cobra.Command {
	var keep int
	var yes bool
	cmd := &cobra.Command{
		Use:     "prune [id...]",
		Aliases: []string{"clean"},
		Short:   "Delete old installed versions (all apps when no id is given)",
		Long: "Delete old version directories. The count is controlled by " +
			"defaults.prune_keep: 0 (the default) keeps only the current " +
			"version, N keeps the newest N versions including the current " +
			"one, and -1 keeps everything. Pass app ids to limit the cleanup, " +
			"or leave them out to clean every app in one go.",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := newService()
			if err != nil {
				return err
			}
			// An explicit --keep wins; otherwise honour the config so a bare
			// "ghpm prune" matches what upgrades do automatically.
			if !cmd.Flags().Changed("keep") {
				keep = svc.Cfg.Defaults.PruneKeep
			}
			if keep < 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "Keeping every version (prune_keep or --keep is -1).")
				return nil
			}
			prompt := "Remove all old versions, keeping only the current one?"
			if keep > 1 {
				prompt = fmt.Sprintf("Keep the newest %d versions per app?", keep)
			}
			if !yes && !confirm(prompt) {
				fmt.Fprintln(cmd.ErrOrStderr(), "aborted")
				return nil
			}
			ids, err := resolveIDs(svc, args)
			if err != nil {
				return err
			}
			removed, err := svc.Prune(ids, keep)
			if err != nil {
				return err
			}
			if len(removed) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "Nothing to prune.")
				return nil
			}
			// Sort ids so scripted output is stable across runs.
			names := make([]string, 0, len(removed))
			for id := range removed {
				names = append(names, id)
			}
			sort.Strings(names)
			for _, id := range names {
				fmt.Fprintf(cmd.OutOrStdout(), "%s: removed %v\n", id, removed[id])
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&keep, "keep", 0, "versions to keep including the current one (default from prune_keep)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}
