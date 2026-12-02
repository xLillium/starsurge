package notify

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

// MarkdownNotifier writes the original digest to a dated file and/or a writer.
type MarkdownNotifier struct {
	ReportDir string
	WriteFile bool
	Stdout    io.Writer
}

// Name identifies this destination.
func (MarkdownNotifier) Name() string { return "markdown" }

// ReportPath returns the file path for the UTC report day.
func (n MarkdownNotifier) ReportPath(day time.Time) string {
	return filepath.Join(n.ReportDir, day.UTC().Format(time.DateOnly)+".md")
}

// Send writes a complete report before replacing any existing file.
func (n MarkdownNotifier) Send(ctx context.Context, day time.Time, markdown string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if n.WriteFile && n.ReportDir != "" {
		if err := os.MkdirAll(n.ReportDir, 0o750); err != nil {
			return err
		}
		file, err := os.CreateTemp(n.ReportDir, ".report-*") // created with mode 0600
		if err != nil {
			return err
		}
		defer os.Remove(file.Name()) //nolint:errcheck // Already gone after a successful rename.
		_, writeErr := file.WriteString(markdown)
		if err := errors.Join(writeErr, file.Close()); err != nil {
			return err
		}
		if err := os.Rename(file.Name(), n.ReportPath(day)); err != nil {
			return err
		}
	}
	if n.Stdout != nil {
		_, err := io.WriteString(n.Stdout, markdown)
		return err
	}
	return nil
}
