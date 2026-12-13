//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

func echoOff() func() {
	h := windows.Handle(os.Stdin.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		return func() {}
	}
	windows.SetConsoleMode(h, mode&^windows.ENABLE_ECHO_INPUT)
	return func() { windows.SetConsoleMode(h, mode) }
}
