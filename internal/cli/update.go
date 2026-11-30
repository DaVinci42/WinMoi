package cli

import (
	"fmt"
	"strings"

	"github.com/davinci42/WinMoi/internal/exitcode"
	"github.com/davinci42/WinMoi/internal/linker"
	"github.com/davinci42/WinMoi/internal/scoop"
	"github.com/davinci42/WinMoi/internal/skills"
	"github.com/davinci42/WinMoi/internal/state"
	"github.com/spf13/cobra"
)

func newUpdateCmd(g *GlobalOptions) *cobra.Command {
	var (
		only         string
		manifestOnly bool
		updateAll    bool
		doClean      bool
		noClean      bool
		keep         int
		onConflict   string
	)

	cmd := &cobra.Command{
		Use:     "update",
		Aliases: []string{"up"},
		Short:   "Update private bucket, Scoop packages, config_repo, links, skills, and clean up",
		RunE: func(cmd *cobra.Command, _ []string) error {
			switch only {
			case "", "bucket", "pkg", "skills":
			default:
				return exitcode.Configf("invalid --only value %q (expected bucket|pkg|skills)", only)
			}

			cfg, cleanup, err := g.loadConfig()
			if err != nil {
				return err
			}
			defer cleanup()

			return g.withLock(func() error {
				ctx := cmd.Context()
				out := cmd.OutOrStdout()
				r := g.newRunner(cmd)
				st, err := state.Load(g.statePath())
				if err != nil {
					return err
				}

				mgr := scoop.NewManager(cfg.ScoopRoot, r, out)
				var failures []string

				if only == "" || only == "bucket" {
					bucketDir := cfg.BucketDir()
					bRep, err := mgr.UpdatePrivateBucket(ctx, bucketDir)
					if err != nil {
						failures = append(failures, fmt.Sprintf("private bucket: %v", err))
					}
					for k, ferr := range bRep.Failed {
						failures = append(failures, fmt.Sprintf("bucket %s: %v", k, ferr))
					}
					if !bRep.Skipped {
						if len(bRep.Updated) > 0 {
							fmt.Fprintf(out, "private bucket updated (%d): %s\n", len(bRep.Updated), strings.Join(bRep.Updated, ", "))
							fmt.Fprintf(out, "hint: review and commit/push changes in %s when ready\n", bucketDir)
						} else if err == nil && len(bRep.Failed) == 0 {
							fmt.Fprintf(out, "private bucket: checked %d manifest(s), up to date\n", len(bRep.Checked))
						}
					}
				}

				if only == "" || only == "pkg" {
					allPkgs := !manifestOnly
					if cmd.Flags().Changed("all") && !manifestOnly {
						allPkgs = updateAll
					}
					uRep, err := mgr.Update(ctx, cfg.Manifest.Packages, allPkgs)
					if err != nil {
						failures = append(failures, fmt.Sprintf("scoop update: %v", err))
					}
					for k, ferr := range uRep.Failed {
						failures = append(failures, fmt.Sprintf("update %s: %v", k, ferr))
					}
					fmt.Fprintf(out, "packages updated: %d, failed: %d\n", len(uRep.Updated), len(uRep.Failed))
					if len(uRep.LockedApps) > 0 {
						fmt.Fprintf(cmd.ErrOrStderr(),
							"warning: the following apps appear locked by running processes: %s (close them and retry)\n",
							strings.Join(uRep.LockedApps, ", "))
					}
				}

				if only == "" {
					if _, err := linker.SyncConfigRepo(ctx, cfg, r, true, out); err != nil {
						failures = append(failures, fmt.Sprintf("config_repo: %v", err))
					}
					lRep := linker.ApplyLinks(cfg.AllLinks(), st, linker.ApplyOptions{
						OnConflict: onConflict,
						DryRun:     g.DryRun,
						Out:        out,
					})
					for k, ferr := range lRep.Failed {
						failures = append(failures, fmt.Sprintf("link %s: %v", k, ferr))
					}
					fmt.Fprintf(out, "links refreshed: %d created, %d skipped, %d failed\n",
						len(lRep.Created), len(lRep.Skipped), len(lRep.Failed))
				}

				if only == "" || only == "skills" {
					sRep := skills.Update(ctx, cfg, st, r, skills.ApplyOptions{
						OnConflict: onConflict,
						DryRun:     g.DryRun,
						Out:        out,
					})
					for k, ferr := range sRep.Failed {
						failures = append(failures, fmt.Sprintf("skills %s: %v", k, ferr))
					}
				}

				shouldClean := !noClean && (only == "" || doClean)
				if shouldClean {
					keepN := keep
					if keepN <= 0 {
						keepN = cfg.Manifest.Clean.KeepVersions
					}
					cRep, err := mgr.Clean(ctx, keepN, false)
					if err != nil {
						failures = append(failures, fmt.Sprintf("clean: %v", err))
					}
					for k, ferr := range cRep.Failed {
						failures = append(failures, fmt.Sprintf("clean %s: %v", k, ferr))
					}
					fmt.Fprintf(out, "cleaned: %d old versions (%s), %d cache files (%s)\n",
						len(cRep.RemovedVersions), scoop.FormatBytes(cRep.VersionsBytes),
						cRep.CacheFiles, scoop.FormatBytes(cRep.CacheBytes))
				}

				if !g.DryRun {
					if err := state.Save(g.statePath(), st); err != nil {
						return err
					}
				}

				if len(failures) > 0 {
					for _, f := range failures {
						fmt.Fprintf(cmd.ErrOrStderr(), "error: %s\n", f)
					}
					return exitcode.Partialf("%d operation(s) failed during update", len(failures))
				}
				return nil
			})
		},
	}

	cmd.Flags().StringVar(&only, "only", "", "Limit scope: bucket|pkg|skills")
	cmd.Flags().BoolVar(&manifestOnly, "manifest-only", false, "Update only Scoop packages declared in manifest.toml")
	cmd.Flags().BoolVar(&updateAll, "all", true, "Update all installed Scoop packages (default true)")
	cmd.Flags().BoolVar(&noClean, "no-clean", false, "Skip Scoop cleanup after updating")
	cmd.Flags().BoolVar(&doClean, "clean", false, "Run Scoop cleanup even when --only is set")
	cmd.Flags().IntVar(&keep, "keep", 0, "Override clean.keep_versions during cleanup")
	cmd.Flags().StringVar(&onConflict, "on-conflict", linker.ConflictBackup, "Conflict strategy: backup|skip|overwrite")

	return cmd
}
