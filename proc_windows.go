package main

import (
	"os/exec"
	"strconv"
)

func startInGroup(*exec.Cmd) {}

// askToStop does nothing: console programs on Windows have no SIGTERM. They
// still see the end of stdin.
func askToStop(*exec.Cmd) {}

// treeAlive is only used to extend the grace period after askToStop.
func treeAlive(*exec.Cmd) bool { return false }

func killTree(cmd *exec.Cmd) error {
	if err := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run(); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}
