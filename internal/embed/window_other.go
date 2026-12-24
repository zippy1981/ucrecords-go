//go:build !windows

package embed

import "os/exec"

// hideWindow does nothing: only Windows opens a console window for a console program.
func hideWindow(*exec.Cmd) {}
