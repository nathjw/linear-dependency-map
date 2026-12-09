//go:build !unix

package credentials

import "os/exec"

// The Windows provider uses in-process credential APIs, not subprocesses.
// exec.CommandContext's default Cancel kills the helper and Run waits for it.
func configureKeyringCommand(command *exec.Cmd) {}

func runKeyringCommand(command *exec.Cmd) error { return command.Run() }
