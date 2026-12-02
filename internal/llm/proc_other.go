//go:build !windows

package llm

import "os/exec"

func applyProcAttr(*exec.Cmd) {}
