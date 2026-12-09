package credentials

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
)

func configureKeyringCommand(command *exec.Cmd) {
	// Parent-death protection also covers an abrupt exit where the parent's
	// deferred cancellation cannot run. The Linux provider runs in this helper.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	command.Cancel = func() error {
		err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}

func runKeyringCommand(command *exec.Cmd) error {
	// Linux delivers Pdeathsig when the creating thread exits. Keep that thread
	// alive until the helper is reaped, even if the Go runtime retires threads.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	return command.Run()
}
