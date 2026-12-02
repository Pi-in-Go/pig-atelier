//go:build windows

package frontend

import (
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32                       = syscall.NewLazyDLL("kernel32.dll")
	procGetConsoleScreenBufferInfo = kernel32.NewProc("GetConsoleScreenBufferInfo")
)

type coord struct {
	X int16
	Y int16
}

type smallRect struct {
	Left   int16
	Top    int16
	Right  int16
	Bottom int16
}

type consoleScreenBufferInfo struct {
	Size              coord
	CursorPosition    coord
	Attributes        uint16
	Window            smallRect
	MaximumWindowSize coord
}

func defaultStdoutFD() uintptr {
	return 0
}

func queryTerminalSize(fd uintptr) (cols, rows int, ok bool) {
	h := syscall.Handle(fd)
	if h == 0 {
		var err error
		h, err = syscall.GetStdHandle(syscall.STD_OUTPUT_HANDLE)
		if err != nil {
			return 0, 0, false
		}
	}
	var info consoleScreenBufferInfo
	r1, _, _ := procGetConsoleScreenBufferInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&info)))
	if r1 == 0 {
		return 0, 0, false
	}
	c := int(info.Window.Right-info.Window.Left) + 1
	r := int(info.Window.Bottom-info.Window.Top) + 1
	if c <= 0 || r <= 0 {
		return 0, 0, false
	}
	return c, r, true
}

func watchResize(onResize func()) func() {
	done := make(chan struct{})
	lastC, lastR, _ := queryTerminalSize(0)
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if c, r, ok := queryTerminalSize(0); ok && (c != lastC || r != lastR) {
					lastC, lastR = c, r
					onResize()
				}
			}
		}
	}()
	return func() {
		select {
		case <-done:
		default:
			close(done)
		}
	}
}
