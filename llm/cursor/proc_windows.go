//go:build windows

package cursor

import "os/exec"

// killProcessGroup keeps exec's default: cancellation kills the process.
func killProcessGroup(*exec.Cmd) {}
