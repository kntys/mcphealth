//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// startInGroup makes the command lead its own process group, so that killTree
// also reaches the servers that launchers such as npx start as children.
func startInGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// askToStop gives the servers a chance to clean up before killTree.
func askToStop(cmd *exec.Cmd) {
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
}

// treeAlive reports whether any process of the group is left.
func treeAlive(cmd *exec.Cmd) bool {
	return syscall.Kill(-cmd.Process.Pid, 0) == nil
}

func killTree(cmd *exec.Cmd) error {
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
