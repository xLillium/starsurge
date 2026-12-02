package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"sync"
)

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var envMu sync.Mutex

// LoadEnv fills unset environment variables from a file of KEY=VALUE lines.
// A missing file is optional. Values are literal, without shell expansion.
func LoadEnv(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	type assignment struct{ key, value string }
	var values []assignment
	lineNumber := 0
	content := strings.TrimPrefix(string(data), "\uFEFF")
	for line := range strings.SplitSeq(content, "\n") {
		lineNumber++
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export") && len(line) > 6 && (line[6] == ' ' || line[6] == '\t') {
			line = strings.TrimSpace(line[6:])
		}
		key, value, ok := strings.Cut(line, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok || !envName.MatchString(key) || strings.ContainsRune(value, 0) {
			return fmt.Errorf("%s:%d: invalid environment assignment", path, lineNumber)
		}
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		values = append(values, assignment{key, value})
	}
	envMu.Lock()
	defer envMu.Unlock()
	for _, v := range values {
		if _, exists := os.LookupEnv(v.key); !exists {
			if err := os.Setenv(v.key, v.value); err != nil {
				return fmt.Errorf("set environment variable %s: %w", v.key, err)
			}
		}
	}
	return nil
}
