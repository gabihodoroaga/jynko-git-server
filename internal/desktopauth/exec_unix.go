//go:build !windows

package desktopauth

import "syscall"

func execReplaceProcess(binaryPath string, argv []string, env []string) error {
	return syscall.Exec(binaryPath, argv, env)
}
