//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd && !windows

package frontend

func defaultStdoutFD() uintptr {
	return 0
}

func queryTerminalSize(_ uintptr) (cols, rows int, ok bool) {
	return 0, 0, false
}

func watchResize(onResize func()) func() {
	return func() {}
}
