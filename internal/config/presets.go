package config

import (
	"embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed presets/*.toml
var presets embed.FS

// PresetNames returns the embedded preset names in lexical order.
func PresetNames() []string {
	entries, err := presets.ReadDir("presets")
	if err != nil {
		panic(err) // The embed pattern requires this directory at build time.
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = strings.TrimSuffix(entry.Name(), ".toml")
	}
	return names
}

// PresetTOML returns a fresh copy of the named starter configuration.
func PresetTOML(name string) ([]byte, error) {
	if !slices.Contains(PresetNames(), name) {
		return nil, fmt.Errorf("unknown preset %q", name)
	}
	return presets.ReadFile("presets/" + name + ".toml")
}

// WritePreset installs a starter configuration and creates its parent directory.
// An existing destination is replaced only when force is true.
func WritePreset(name, destPath string, force bool) error {
	data, err := PresetTOML(name)
	if err != nil {
		return err
	}
	dir := filepath.Dir(destPath)
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if !force {
		f, openErr := os.OpenFile(destPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if openErr != nil {
			return openErr
		}
		if writeErr := writeAndClose(f, data); writeErr != nil {
			return errors.Join(writeErr, os.Remove(destPath))
		}
		return nil
	}
	// Complete the write before replacing a user's existing configuration.
	f, err := os.CreateTemp(dir, ".starsurge-*.tmp")
	if err != nil {
		return err
	}
	if err := writeAndClose(f, data); err != nil {
		return errors.Join(err, os.Remove(f.Name()))
	}
	if err := os.Rename(f.Name(), destPath); err != nil {
		return errors.Join(err, os.Remove(f.Name()))
	}
	return nil
}

func writeAndClose(f *os.File, data []byte) error {
	_, err := f.Write(data)
	return errors.Join(err, f.Close())
}
