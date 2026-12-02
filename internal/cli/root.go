// Package cli provides the StarSurge command tree.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/xLillium/starsurge/internal/config"
	"github.com/xLillium/starsurge/internal/github"
	"github.com/xLillium/starsurge/internal/notify"
)

// BuildInfo identifies the installed build.
type BuildInfo struct{ Version, Commit, Date string }

// Deps supplies process and network dependencies. Nil fields use CLI defaults.
type Deps struct {
	Build         BuildInfo
	Stdout        io.Writer
	Stderr        io.Writer
	Now           func() time.Time
	ResolveToken  func(context.Context) (token, source string)
	NewGitHub     func(token, userAgent string) *github.Client
	DiscoverChats func(ctx context.Context, token string) ([]notify.Chat, error)
}

type app struct {
	Deps
	configFlag string
}

// Execute runs the CLI using the process arguments.
func Execute(ctx context.Context, build BuildInfo, stdout, stderr io.Writer) error {
	return NewRootCommand(Deps{Build: build, Stdout: stdout, Stderr: stderr}).ExecuteContext(ctx)
}

// NewRootCommand constructs an independent command tree.
func NewRootCommand(deps Deps) *cobra.Command {
	if deps.Stdout == nil {
		deps.Stdout = os.Stdout
	}
	if deps.Stderr == nil {
		deps.Stderr = os.Stderr
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.ResolveToken == nil {
		deps.ResolveToken = github.ResolveToken
	}
	if deps.NewGitHub == nil {
		deps.NewGitHub = func(token, agent string) *github.Client {
			return github.NewClient(token, github.WithUserAgent(agent))
		}
	}
	if deps.DiscoverChats == nil {
		deps.DiscoverChats = func(ctx context.Context, token string) ([]notify.Chat, error) {
			return notify.DiscoverChats(ctx, token, "", nil)
		}
	}
	a := &app{Deps: deps}
	root := &cobra.Command{
		Use: "starsurge", Short: "GitHub breakout radar & daily release digest CLI",
		SilenceUsage: true, SilenceErrors: true,
		Version: fmt.Sprintf("%s (commit %s, built %s)", deps.Build.Version, deps.Build.Commit, deps.Build.Date),
	}
	root.SetVersionTemplate("starsurge {{.Version}}\n")
	root.SetOut(deps.Stdout)
	root.SetErr(deps.Stderr)
	root.PersistentFlags().StringVar(&a.configFlag, "config", "", "Path to config.toml (defaults to the StarSurge config directory)")
	version := &cobra.Command{Use: "version", Short: "Print build information", Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(a.Stdout, "starsurge", root.Version)
			return err
		},
	}
	root.AddCommand(version, a.initCommand(), a.runCommand())
	root.AddCommand(&cobra.Command{Use: "doctor", Short: "Check configuration and dependencies", Args: cobra.NoArgs, RunE: a.doctor})
	notifications := &cobra.Command{Use: "notify", Short: "Check digest delivery", Args: cobra.NoArgs}
	notifications.AddCommand(&cobra.Command{Use: "test", Short: "Send a test digest", Args: cobra.NoArgs, RunE: a.testNotifiers})
	telegram := &cobra.Command{Use: "telegram", Short: "Set up Telegram delivery", Args: cobra.NoArgs}
	telegram.AddCommand(&cobra.Command{Use: "discover", Short: "List chats observed by your bot", Args: cobra.NoArgs, RunE: a.discover})
	root.AddCommand(notifications, telegram)
	return root
}

func configPath(flag string) (string, error) {
	if flag == "" {
		return config.DefaultConfigPath()
	}
	return filepath.Abs(flag)
}

func loadConfigAndEnv(cfgFlag string) (*config.Config, string, error) {
	path, err := configPath(cfgFlag)
	if err != nil {
		return nil, "", err
	}
	dir := filepath.Dir(path)
	if err = config.LoadEnv(filepath.Join(dir, ".env")); err != nil {
		return nil, path, err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, path, err
	}
	if cwd != dir {
		if err = config.LoadEnv(".env"); err != nil {
			return nil, path, err
		}
	}
	cfg, err := config.Load(path)
	if err != nil {
		var fileErr *fs.PathError
		if errors.As(err, &fileErr) {
			return nil, path, fileErr
		}
		// Parser and validation errors can quote credentials pasted into TOML.
		return nil, path, fmt.Errorf("%s: invalid TOML or configuration values", path)
	}
	return cfg, path, cfg.ResolvePaths(dir)
}

func (a *app) initCommand() *cobra.Command {
	var preset string
	var force bool
	cmd := &cobra.Command{Use: "init", Short: "Install a starter configuration", Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			path, err := configPath(a.configFlag)
			if err != nil {
				return err
			}
			if err = config.WritePreset(preset, path, force); err != nil {
				if errors.Is(err, fs.ErrExist) {
					return fmt.Errorf("%s already exists (use --force to replace it)", path)
				}
				return err
			}
			next := ""
			if a.configFlag != "" {
				next = fmt.Sprintf(" --config \"%s\"", path)
			}
			_, err = fmt.Fprintf(a.Stdout, "Installed %s preset at %s\nRun starsurge doctor%s, then starsurge run%s --dry-run --stdout.\n", preset, path, next, next)
			return err
		},
	}
	cmd.Flags().StringVar(&preset, "preset", "ai-agents", "Starter preset ("+strings.Join(config.PresetNames(), ", ")+")")
	cmd.Flags().BoolVar(&force, "force", false, "Replace an existing configuration")
	return cmd
}
