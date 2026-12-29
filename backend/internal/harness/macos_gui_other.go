//go:build !darwin

package harness

import (
	"errors"
	"runtime"
)

// WindowInfo describes an on-screen window.
type WindowInfo struct {
	App    string `json:"app"`
	Title  string `json:"title"`
	PID    int    `json:"pid"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

func CheckMacPermissions() PermissionStatus {
	return PermissionStatus{
		Platform: runtime.GOOS,
	}
}

func nativeMouseMove(x, y float64) error {
	return errors.New("GUI mouse control is only supported on macOS")
}

func nativeMouseClick(x, y float64, button string, clicks int) error {
	return errors.New("GUI mouse control is only supported on macOS")
}

func nativeMouseDrag(x1, y1, x2, y2 float64) error {
	return errors.New("GUI mouse control is only supported on macOS")
}

func nativeMouseScroll(x, y float64, deltaX, deltaY int) error {
	return errors.New("GUI mouse control is only supported on macOS")
}

func nativeKeyboardType(text string) error {
	return errors.New("GUI keyboard control is only supported on macOS")
}

func nativeKeyPress(key string, modifiers []string) error {
	return errors.New("GUI keyboard control is only supported on macOS")
}

func nativeListWindows() []WindowInfo {
	return nil
}
