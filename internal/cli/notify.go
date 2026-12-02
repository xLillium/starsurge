package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/xLillium/starsurge/internal/config"
	"github.com/xLillium/starsurge/internal/notify"
)

const testDigest = "# StarSurge Notification Test\n\nYour **StarSurge** notifier configuration is working."

func (a *app) testNotifiers(cmd *cobra.Command, _ []string) error {
	cfg, _, err := loadConfigAndEnv(a.configFlag)
	if err != nil {
		return err
	}
	// Keep the test file away from today's real report.
	cfg.General.ReportDir = filepath.Join(cfg.General.ReportDir, "test")
	day := a.Now()
	var failed []error
	var report strings.Builder
	// Construct destinations independently so missing credentials for one
	// service do not prevent testing the others.
	settings := cfg.Notify
	noFile := config.MarkdownNotifyConfig{Enabled: new(false)}
	for _, target := range []struct {
		name     string
		settings config.NotifyConfig
	}{
		{"markdown", config.NotifyConfig{Markdown: settings.Markdown}},
		{"telegram", config.NotifyConfig{Markdown: noFile, Telegram: settings.Telegram}},
		{"discord", config.NotifyConfig{Markdown: noFile, Discord: settings.Discord}},
		{"slack", config.NotifyConfig{Markdown: noFile, Slack: settings.Slack}},
	} {
		cfg.Notify = target.settings
		destinations, buildErr := notify.BuildFromConfig(*cfg, a.Stdout)
		if buildErr != nil {
			fmt.Fprintln(&report, "FAIL", target.name)
			failed = append(failed, fmt.Errorf("%s: %w", target.name, buildErr))
			continue
		}
		for _, dest := range destinations {
			if sendErr := dest.Send(cmd.Context(), day, testDigest); sendErr != nil {
				fmt.Fprintln(&report, "FAIL", dest.Name())
				failed = append(failed, fmt.Errorf("%s: %w", dest.Name(), sendErr))
			} else {
				fmt.Fprintln(&report, "OK  ", dest.Name())
			}
		}
	}
	if report.Len() == 0 {
		report.WriteString("No notifiers enabled.\n")
	}
	out := a.Stdout
	if settings.Markdown.Stdout {
		out = a.Stderr
	}
	_, err = fmt.Fprint(out, report.String())
	return errors.Join(append(failed, err)...)
}

func (a *app) discover(cmd *cobra.Command, _ []string) error {
	cfg, path, err := loadConfigAndEnv(a.configFlag)
	name := "TELEGRAM_BOT_TOKEN"
	chatIDEnv := "TELEGRAM_CHAT_ID"
	if err == nil {
		name = cfg.Notify.Telegram.BotTokenEnv
		if envName.MatchString(cfg.Notify.Telegram.ChatIDEnv) {
			chatIDEnv = cfg.Notify.Telegram.ChatIDEnv
		}
	} else {
		var fileErr *fs.PathError
		if !errors.As(err, &fileErr) || fileErr.Path != path || !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if !envName.MatchString(name) {
		return errors.New("telegram: expected a bot token environment variable name")
	}
	token := strings.TrimSpace(os.Getenv(name))
	if token == "" {
		return fmt.Errorf("telegram: set %s before discovering chats", name)
	}
	chats, err := a.DiscoverChats(cmd.Context(), token)
	if err != nil {
		// Discovery implementations may include the bot URL in transport errors.
		return errors.New("telegram: could not retrieve updates (check the bot token and network)")
	}
	if len(chats) == 0 {
		return errors.New("no Telegram chats found: message the bot first, then run discover again")
	}
	for _, chat := range chats {
		clean := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, chat.Label)
		label := strings.Join(strings.Fields(clean), " ")
		if _, err := fmt.Fprintf(a.Stdout, "%s=%d  (%s)\n", chatIDEnv, chat.ID, label); err != nil {
			return err
		}
	}
	return nil
}
