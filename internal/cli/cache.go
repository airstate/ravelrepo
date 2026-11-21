package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/social-square/ravel/internal/cache"
	"github.com/social-square/ravel/internal/config"
)

func newCache(app *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "cache",
		Short: "Inspect and trim the shared output cache",
		Long: "The cache is shared by the main checkout and every worktree. It lives at\n" +
			"RAVEL_CACHE_DIR, else cache.dir in ravel.json, else <main checkout>/.ravel-cache.",
		Example: "  rav cache path\n  rav cache prune\n  rav cache clear --json",
	}
	command.AddCommand(
		app.cacheCommand("path", "Print the cache directory and its size", func(*cache.Cache, *config.Config) (int, error) { return 0, nil }),
		app.cacheCommand("prune", "Delete the least recently used entries until the cache fits cache.maxSizeMB", func(store *cache.Cache, cfg *config.Config) (int, error) {
			return store.Prune(int64(maxSizeMB(cfg)) << 20)
		}),
		app.cacheCommand("clear", "Delete every entry", func(store *cache.Cache, _ *config.Config) (int, error) { return store.Clear() }),
	)
	return command
}

func (app *App) cacheCommand(name, short string, act func(*cache.Cache, *config.Config) (int, error)) *cobra.Command {
	return &cobra.Command{
		Use:   name,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ws, cfg, err := app.Workspace()
			if err != nil {
				return err
			}
			store := &cache.Cache{Dir: cacheDirFor(ws.Root, cfg.Cache.Dir)}
			deleted, err := act(store, cfg)
			if err != nil {
				return err
			}
			usage := store.Usage()
			if app.Printer.JSON() {
				return app.Printer.Document("cache", map[string]any{
					"dir": store.Dir, "entries": usage.Entries, "bytes": usage.Bytes, "maxBytes": int64(maxSizeMB(cfg)) << 20, "deleted": deleted,
				})
			}
			if name != "path" {
				app.Printer.Line("deleted %d entries", deleted)
			}
			app.Printer.Line("%s", store.Dir)
			app.Printer.Line("%s", app.Printer.Paint(styleMuted, fmt.Sprintf("%d entries · %s of %d MB", usage.Entries, megabytes(usage.Bytes), maxSizeMB(cfg))))
			return nil
		},
	}
}

func maxSizeMB(cfg *config.Config) int {
	if cfg.Cache.MaxSizeMB > 0 {
		return cfg.Cache.MaxSizeMB
	}
	return config.DefaultMaxSizeMB
}

func megabytes(bytes int64) string { return fmt.Sprintf("%.1f MB", float64(bytes)/(1<<20)) }
