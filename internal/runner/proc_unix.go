//go:build unix

package runner

import (
	"os/exec"
	"syscall"
)

// configureProc pone al hijo en su propio grupo de procesos y hace que la
// cancelación mate el grupo entero (T11), no solo el proceso directo.
func configureProc(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
