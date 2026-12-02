package config

import (
	"os"
	"path/filepath"
)

func xdgDir(variable string, fallback string) (string, error) {
	if dir := os.Getenv(variable); filepath.IsAbs(dir) {
		return filepath.Join(dir, "starsurge"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, fallback, "starsurge"), nil
}

// DefaultConfigPath returns the XDG config location for config.toml.
func DefaultConfigPath() (string, error) {
	dir, err := xdgDir("XDG_CONFIG_HOME", ".config")
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.toml"), nil
}

// DefaultDataDir returns the application's directory under XDG_DATA_HOME.
func DefaultDataDir() (string, error) {
	return xdgDir("XDG_DATA_HOME", filepath.Join(".local", "share"))
}

// ResolvePaths makes relative storage paths absolute using baseDir, which
// defaults to DefaultDataDir. It does not create the files or directories.
func (c *Config) ResolvePaths(baseDir string) error {
	if filepath.IsAbs(c.General.DBPath) && filepath.IsAbs(c.General.ReportDir) {
		return nil
	}
	if baseDir == "" {
		var err error
		baseDir, err = DefaultDataDir()
		if err != nil {
			return err
		}
	}
	baseDir, err := filepath.Abs(baseDir)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(c.General.DBPath) {
		c.General.DBPath = filepath.Join(baseDir, c.General.DBPath)
	}
	if !filepath.IsAbs(c.General.ReportDir) {
		c.General.ReportDir = filepath.Join(baseDir, c.General.ReportDir)
	}
	return nil
}
