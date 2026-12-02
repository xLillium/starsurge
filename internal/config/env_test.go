package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := LoadEnv(path); err != nil {
		t.Fatal(err)
	}
	if err := LoadEnv(dir); err == nil {
		t.Fatal("expected directory read to fail")
	}
	const prefix = "STARSURGE_CONFIG_TEST_"
	want := map[string]string{
		"EXISTING": "keep", "EMPTY": "", "SINGLE": "  literal=value  ",
		"DOUBLE": "one # two", "NEW": "first", "BLANK": "",
	}
	for suffix := range want {
		key := prefix + suffix
		t.Setenv(key, want[suffix])
		if suffix != "EXISTING" && suffix != "EMPTY" {
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	lines := []string{
		"", "  # comment", prefix + "EXISTING=replace", prefix + "EMPTY=replace",
		" export " + prefix + "SINGLE = '  literal=value  '", prefix + "DOUBLE=\"one # two\"",
		prefix + "NEW=first", prefix + "NEW=second", prefix + "BLANK=",
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\r\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := LoadEnv(path); err != nil {
		t.Fatal(err)
	}
	for suffix, value := range want {
		if got, ok := os.LookupEnv(prefix + suffix); !ok || got != value {
			t.Errorf("%s = %q (present %t), want %q", suffix, got, ok, value)
		}
	}
}

func TestLoadEnvMalformed(t *testing.T) {
	const key = "STARSURGE_CONFIG_TEST_PARTIAL"
	t.Setenv(key, "")
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), ".env")
	for _, invalid := range []string{"malformed", "bad key=sensitive", "valid=sensitive\x00"} {
		if err := os.WriteFile(path, []byte(key+"=prior\n"+invalid), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := LoadEnv(path); err == nil || !strings.Contains(err.Error(), ":2:") || strings.Contains(err.Error(), "sensitive") {
			t.Fatalf("malformed line error: %v", err)
		}
		if _, ok := os.LookupEnv(key); ok {
			t.Fatal("partially applied malformed file")
		}
	}
}
