//go:build !unix

package drive

import "os/exec"

func configureOperationCommand(_ *exec.Cmd) {}
