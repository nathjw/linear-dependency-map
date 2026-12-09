//go:build unix && !linux

package credentials

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func configureKeyringCommand(command *exec.Cmd) {
	// macOS's provider launches /usr/bin/security; cancel the entire private
	// process group so provider descendants cannot survive a cancelled helper.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error {
		err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}

func runKeyringCommand(command *exec.Cmd) error { return command.Run() }
