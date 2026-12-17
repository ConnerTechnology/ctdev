//go:build !unix

package sysutil

import "os/exec"

func ConfigureProcessGroup(*exec.Cmd) {}
