//go:build darwin

package harness

/*
#cgo darwin LDFLAGS: -framework CoreGraphics -framework ApplicationServices -framework CoreFoundation
#include <CoreGraphics/CoreGraphics.h>
#include <ApplicationServices/ApplicationServices.h>
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>
#include <unistd.h>

static int tt_has_accessibility(void) {
    return AXIsProcessTrusted() ? 1 : 0;
}

static int tt_has_screen_recording(void) {
    return CGPreflightScreenCaptureAccess() ? 1 : 0;
}

static void tt_main_display_info(int *logical_w, int *logical_h, double *scale) {
    CGDirectDisplayID mainID = CGMainDisplayID();
    CGRect bounds = CGDisplayBounds(mainID);
    size_t pixW = CGDisplayPixelsWide(mainID);
    *logical_w = (int)bounds.size.width;
    *logical_h = (int)bounds.size.height;
    if (bounds.size.width > 0) {
        *scale = (double)pixW / bounds.size.width;
    } else {
        *scale = 1.0;
    }
}

static int tt_mouse_move(double x, double y) {
    CGPoint pt = CGPointMake(x, y);
    CGEventRef ev = CGEventCreateMouseEvent(NULL, kCGEventMouseMoved, pt, kCGMouseButtonLeft);
    if (!ev) return -1;
    CGEventPost(kCGHIDEventTap, ev);
    CFRelease(ev);
    return 0;
}

static int tt_mouse_click(double x, double y, int button, int clicks) {
    CGPoint pt = CGPointMake(x, y);
    CGEventType downType = kCGEventLeftMouseDown;
    CGEventType upType = kCGEventLeftMouseUp;
    CGMouseButton cgBtn = kCGMouseButtonLeft;
    if (button == 1) {
        downType = kCGEventRightMouseDown;
        upType = kCGEventRightMouseUp;
        cgBtn = kCGMouseButtonRight;
    } else if (button == 2) {
        downType = kCGEventOtherMouseDown;
        upType = kCGEventOtherMouseUp;
        cgBtn = kCGMouseButtonCenter;
    }

    if (clicks < 1) clicks = 1;
    if (clicks > 3) clicks = 3;

    // Move cursor to target first so hover states and target windows update cleanly.
    CGEventRef moveEv = CGEventCreateMouseEvent(NULL, kCGEventMouseMoved, pt, cgBtn);
    if (moveEv) {
        CGEventPost(kCGHIDEventTap, moveEv);
        CFRelease(moveEv);
        usleep(15000);
    }

    for (int i = 1; i <= clicks; i++) {
        CGEventRef down = CGEventCreateMouseEvent(NULL, downType, pt, cgBtn);
        CGEventRef up = CGEventCreateMouseEvent(NULL, upType, pt, cgBtn);
        if (!down || !up) {
            if (down) CFRelease(down);
            if (up) CFRelease(up);
            return -1;
        }
        CGEventSetIntegerValueField(down, kCGMouseEventClickState, i);
        CGEventSetIntegerValueField(up, kCGMouseEventClickState, i);
        CGEventPost(kCGHIDEventTap, down);
        usleep(20000);
        CGEventPost(kCGHIDEventTap, up);
        CFRelease(down);
        CFRelease(up);
        if (i < clicks) {
            usleep(35000);
        }
    }
    return 0;
}

static int tt_mouse_drag(double x1, double y1, double x2, double y2) {
    CGPoint start = CGPointMake(x1, y1);
    CGPoint end = CGPointMake(x2, y2);

    CGEventRef moveEv = CGEventCreateMouseEvent(NULL, kCGEventMouseMoved, start, kCGMouseButtonLeft);
    if (moveEv) {
        CGEventPost(kCGHIDEventTap, moveEv);
        CFRelease(moveEv);
        usleep(20000);
    }

    CGEventRef down = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseDown, start, kCGMouseButtonLeft);
    if (!down) return -1;
    CGEventPost(kCGHIDEventTap, down);
    CFRelease(down);
    usleep(30000);

    const int steps = 12;
    for (int i = 1; i <= steps; i++) {
        double t = (double)i / (double)steps;
        CGPoint cur = CGPointMake(x1 + (x2 - x1) * t, y1 + (y2 - y1) * t);
        CGEventRef drag = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseDragged, cur, kCGMouseButtonLeft);
        if (drag) {
            CGEventPost(kCGHIDEventTap, drag);
            CFRelease(drag);
        }
        usleep(15000);
    }

    CGEventRef up = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseUp, end, kCGMouseButtonLeft);
    if (!up) return -1;
    CGEventPost(kCGHIDEventTap, up);
    CFRelease(up);
    return 0;
}

static int tt_mouse_scroll(double x, double y, int delta_x, int delta_y) {
    CGPoint pt = CGPointMake(x, y);
    CGEventRef moveEv = CGEventCreateMouseEvent(NULL, kCGEventMouseMoved, pt, kCGMouseButtonLeft);
    if (moveEv) {
        CGEventPost(kCGHIDEventTap, moveEv);
        CFRelease(moveEv);
        usleep(15000);
    }
    CGEventRef ev = CGEventCreateScrollWheelEvent(NULL, kCGScrollEventUnitLine, 2, (int32_t)delta_y, (int32_t)delta_x);
    if (!ev) return -1;
    CGEventPost(kCGHIDEventTap, ev);
    CFRelease(ev);
    return 0;
}

static int tt_key_press(uint16_t keycode, uint64_t flags) {
    CGEventRef down = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)keycode, true);
    CGEventRef up = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)keycode, false);
    if (!down || !up) {
        if (down) CFRelease(down);
        if (up) CFRelease(up);
        return -1;
    }
    if (flags != 0) {
        CGEventSetFlags(down, (CGEventFlags)flags);
        CGEventSetFlags(up, (CGEventFlags)flags);
    }
    CGEventPost(kCGHIDEventTap, down);
    usleep(20000);
    CGEventPost(kCGHIDEventTap, up);
    CFRelease(down);
    CFRelease(up);
    return 0;
}

static int tt_type_utf16(const uint16_t *chars, int length) {
    if (length <= 0) return 0;
    CGEventRef down = CGEventCreateKeyboardEvent(NULL, 0, true);
    CGEventRef up = CGEventCreateKeyboardEvent(NULL, 0, false);
    if (!down || !up) {
        if (down) CFRelease(down);
        if (up) CFRelease(up);
        return -1;
    }
    CGEventKeyboardSetUnicodeString(down, (UniCharCount)length, (const UniChar *)chars);
    CGEventKeyboardSetUnicodeString(up, (UniCharCount)length, (const UniChar *)chars);
    CGEventPost(kCGHIDEventTap, down);
    usleep(12000);
    CGEventPost(kCGHIDEventTap, up);
    CFRelease(down);
    CFRelease(up);
    return 0;
}

static char* tt_list_windows_json(void) {
    CFArrayRef list = CGWindowListCopyWindowInfo(
        kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements,
        kCGNullWindowID
    );
    if (!list) return NULL;

    CFMutableArrayRef outArr = CFArrayCreateMutable(kCFAllocatorDefault, 0, &kCFTypeArrayCallBacks);
    CFIndex count = CFArrayGetCount(list);
    for (CFIndex i = 0; i < count; i++) {
        CFDictionaryRef dict = (CFDictionaryRef)CFArrayGetValueAtIndex(list, i);
        if (!dict) continue;

        int layer = 0;
        CFNumberRef layerRef = (CFNumberRef)CFDictionaryGetValue(dict, kCGWindowLayer);
        if (layerRef) CFNumberGetValue(layerRef, kCFNumberIntType, &layer);
        if (layer != 0) continue; // normal application windows only

        CFMutableDictionaryRef item = CFDictionaryCreateMutable(
            kCFAllocatorDefault, 0,
            &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks
        );

        CFStringRef owner = (CFStringRef)CFDictionaryGetValue(dict, kCGWindowOwnerName);
        if (owner) CFDictionarySetValue(item, CFSTR("app"), owner);

        CFStringRef title = (CFStringRef)CFDictionaryGetValue(dict, kCGWindowName);
        if (title) CFDictionarySetValue(item, CFSTR("title"), title);

        CFNumberRef pid = (CFNumberRef)CFDictionaryGetValue(dict, kCGWindowOwnerPID);
        if (pid) CFDictionarySetValue(item, CFSTR("pid"), pid);

        CFDictionaryRef bounds = (CFDictionaryRef)CFDictionaryGetValue(dict, kCGWindowBounds);
        if (bounds) CFDictionarySetValue(item, CFSTR("bounds"), bounds);

        CFArrayAppendValue(outArr, item);
        CFRelease(item);
    }
    CFRelease(list);

    // Serialize via CFPropertyList -> manual? No, build JSON cleanly with NSJSONSerialization?
    // Pure CoreFoundation does not have JSON serializer, so return newline-delimited tab fields instead!
    CFIndex outCount = CFArrayGetCount(outArr);
    size_t cap = 4096;
    size_t len = 0;
    char *buf = (char *)malloc(cap);
    if (!buf) {
        CFRelease(outArr);
        return NULL;
    }
    buf[0] = '\0';

    for (CFIndex i = 0; i < outCount; i++) {
        CFDictionaryRef item = (CFDictionaryRef)CFArrayGetValueAtIndex(outArr, i);
        char appBuf[256] = {0};
        char titleBuf[512] = {0};
        int pidVal = 0;
        CGRect rect = CGRectZero;

        CFStringRef owner = (CFStringRef)CFDictionaryGetValue(item, CFSTR("app"));
        if (owner) CFStringGetCString(owner, appBuf, sizeof(appBuf), kCFStringEncodingUTF8);

        CFStringRef title = (CFStringRef)CFDictionaryGetValue(item, CFSTR("title"));
        if (title) CFStringGetCString(title, titleBuf, sizeof(titleBuf), kCFStringEncodingUTF8);

        CFNumberRef pid = (CFNumberRef)CFDictionaryGetValue(item, CFSTR("pid"));
        if (pid) CFNumberGetValue(pid, kCFNumberIntType, &pidVal);

        CFDictionaryRef bounds = (CFDictionaryRef)CFDictionaryGetValue(item, CFSTR("bounds"));
        if (bounds) CGRectMakeWithDictionaryRepresentation(bounds, &rect);

        // Sanitize tabs/newlines in app/title
        for (char *p = appBuf; *p; p++) { if (*p == '\t' || *p == '\n' || *p == '\r') *p = ' '; }
        for (char *p = titleBuf; *p; p++) { if (*p == '\t' || *p == '\n' || *p == '\r') *p = ' '; }

        char line[1024];
        int n = snprintf(line, sizeof(line), "%s\t%s\t%d\t%.0f\t%.0f\t%.0f\t%.0f\n",
            appBuf, titleBuf, pidVal, rect.origin.x, rect.origin.y, rect.size.width, rect.size.height);
        if (n <= 0) continue;
        if (len + (size_t)n + 1 > cap) {
            cap = (len + (size_t)n + 1) * 2;
            char *nb = (char *)realloc(buf, cap);
            if (!nb) {
                free(buf);
                CFRelease(outArr);
                return NULL;
            }
            buf = nb;
        }
        memcpy(buf + len, line, (size_t)n);
        len += (size_t)n;
        buf[len] = '\0';
    }
    CFRelease(outArr);
    return buf;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
	"unsafe"
)

// WindowInfo describes an on-screen macOS window in logical screen points.
type WindowInfo struct {
	App    string `json:"app"`
	Title  string `json:"title"`
	PID    int    `json:"pid"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// CheckMacPermissions queries live macOS Accessibility & Screen Recording permissions and main screen bounds.
func CheckMacPermissions() PermissionStatus {
	var lw, lh C.int
	var scale C.double
	C.tt_main_display_info(&lw, &lh, &scale)
	return PermissionStatus{
		Platform:        "darwin",
		Accessibility:   C.tt_has_accessibility() == 1,
		ScreenRecording: C.tt_has_screen_recording() == 1,
		ScreenWidth:     int(lw),
		ScreenHeight:    int(lh),
		ScaleFactor:     float64(scale),
	}
}

func nativeMouseMove(x, y float64) error {
	if C.tt_has_accessibility() == 0 {
		return errors.New("缺少 macOS「辅助功能」权限，请在系统设置 -> 隐私与安全性 -> 辅助功能中勾选本应用")
	}
	if C.tt_mouse_move(C.double(x), C.double(y)) != 0 {
		return errors.New("failed to post mouse move event")
	}
	return nil
}

func nativeMouseClick(x, y float64, button string, clicks int) error {
	if C.tt_has_accessibility() == 0 {
		return errors.New("缺少 macOS「辅助功能」权限，请在系统设置 -> 隐私与安全性 -> 辅助功能中勾选本应用")
	}
	btnCode := 0
	switch strings.ToLower(strings.TrimSpace(button)) {
	case "right":
		btnCode = 1
	case "middle":
		btnCode = 2
	default:
		btnCode = 0
	}
	if clicks <= 0 {
		clicks = 1
	}
	if C.tt_mouse_click(C.double(x), C.double(y), C.int(btnCode), C.int(clicks)) != 0 {
		return errors.New("failed to post mouse click event")
	}
	return nil
}

func nativeMouseDrag(x1, y1, x2, y2 float64) error {
	if C.tt_has_accessibility() == 0 {
		return errors.New("缺少 macOS「辅助功能」权限，请在系统设置 -> 隐私与安全性 -> 辅助功能中勾选本应用")
	}
	if C.tt_mouse_drag(C.double(x1), C.double(y1), C.double(x2), C.double(y2)) != 0 {
		return errors.New("failed to post mouse drag event")
	}
	return nil
}

func nativeMouseScroll(x, y float64, deltaX, deltaY int) error {
	if C.tt_has_accessibility() == 0 {
		return errors.New("缺少 macOS「辅助功能」权限，请在系统设置 -> 隐私与安全性 -> 辅助功能中勾选本应用")
	}
	if C.tt_mouse_scroll(C.double(x), C.double(y), C.int(deltaX), C.int(deltaY)) != 0 {
		return errors.New("failed to post scroll event")
	}
	return nil
}

func nativeKeyboardType(text string) error {
	if C.tt_has_accessibility() == 0 {
		return errors.New("缺少 macOS「辅助功能」权限，请在系统设置 -> 隐私与安全性 -> 辅助功能中勾选本应用")
	}
	// Process newlines and tabs as real keystrokes, and send Unicode runs in chunks of <= 16 UTF-16 units.
	var runBuf []rune
	flushRun := func() error {
		if len(runBuf) == 0 {
			return nil
		}
		u16 := utf16.Encode(runBuf)
		runBuf = runBuf[:0]
		const chunkSize = 16
		for i := 0; i < len(u16); i += chunkSize {
			end := i + chunkSize
			if end > len(u16) {
				end = len(u16)
			}
			chunk := u16[i:end]
			if C.tt_type_utf16((*C.uint16_t)(unsafe.Pointer(&chunk[0])), C.int(len(chunk))) != 0 {
				return errors.New("failed to type unicode text")
			}
		}
		return nil
	}

	for _, r := range text {
		switch r {
		case '\n':
			if err := flushRun(); err != nil {
				return err
			}
			if err := nativeKeyPress("return", nil); err != nil {
				return err
			}
		case '\t':
			if err := flushRun(); err != nil {
				return err
			}
			if err := nativeKeyPress("tab", nil); err != nil {
				return err
			}
		default:
			runBuf = append(runBuf, r)
		}
	}
	return flushRun()
}

func nativeKeyPress(key string, modifiers []string) error {
	if C.tt_has_accessibility() == 0 {
		return errors.New("缺少 macOS「辅助功能」权限，请在系统设置 -> 隐私与安全性 -> 辅助功能中勾选本应用")
	}
	code, ok := macVirtualKeyCode(key)
	if !ok {
		return fmt.Errorf("不支持的按键名: %q", key)
	}
	var flags uint64
	for _, mod := range modifiers {
		switch strings.ToLower(strings.TrimSpace(mod)) {
		case "cmd", "command", "meta", "super":
			flags |= uint64(C.kCGEventFlagMaskCommand)
		case "shift":
			flags |= uint64(C.kCGEventFlagMaskShift)
		case "alt", "opt", "option":
			flags |= uint64(C.kCGEventFlagMaskAlternate)
		case "ctrl", "control":
			flags |= uint64(C.kCGEventFlagMaskControl)
		}
	}
	if C.tt_key_press(C.uint16_t(code), C.uint64_t(flags)) != 0 {
		return errors.New("failed to post key press event")
	}
	return nil
}

func nativeListWindows() []WindowInfo {
	cStr := C.tt_list_windows_json()
	if cStr == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(cStr))
	raw := C.GoString(cStr)
	var out []WindowInfo
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 7 {
			continue
		}
		pid, _ := strconv.Atoi(parts[2])
		x, _ := strconv.Atoi(parts[3])
		y, _ := strconv.Atoi(parts[4])
		w, _ := strconv.Atoi(parts[5])
		h, _ := strconv.Atoi(parts[6])
		if w <= 10 || h <= 10 {
			continue
		}
		out = append(out, WindowInfo{
			App:    parts[0],
			Title:  parts[1],
			PID:    pid,
			X:      x,
			Y:      y,
			Width:  w,
			Height: h,
		})
	}
	return out
}

func macVirtualKeyCode(key string) (uint16, bool) {
	k := strings.ToLower(strings.TrimSpace(key))
	table := map[string]uint16{
		"a": 0x00, "s": 0x01, "d": 0x02, "f": 0x03, "h": 0x04, "g": 0x05, "z": 0x06, "x": 0x07,
		"c": 0x08, "v": 0x09, "b": 0x0B, "q": 0x0C, "w": 0x0D, "e": 0x0E, "r": 0x0F, "y": 0x10,
		"t": 0x11, "1": 0x12, "2": 0x13, "3": 0x14, "4": 0x15, "6": 0x16, "5": 0x17, "=": 0x18,
		"9": 0x19, "7": 0x1A, "-": 0x1B, "8": 0x1C, "0": 0x1D, "]": 0x1E, "o": 0x1F, "u": 0x20,
		"[": 0x21, "i": 0x22, "p": 0x23, "l": 0x25, "j": 0x26, "'": 0x27, "k": 0x28, ";": 0x29,
		"\\": 0x2A, ",": 0x2B, "/": 0x2C, "n": 0x2D, "m": 0x2E, ".": 0x2F, "`": 0x32,
		"return": 0x24, "enter": 0x24,
		"tab":    0x30,
		"space":  0x31, " ": 0x31,
		"delete": 0x33, "backspace": 0x33,
		"escape": 0x35, "esc": 0x35,
		"forwarddelete": 0x75,
		"home":          0x73, "end": 0x77, "pageup": 0x74, "pagedown": 0x79,
		"left": 0x7B, "right": 0x7C, "down": 0x7D, "up": 0x7E,
		"f1": 0x7A, "f2": 0x78, "f3": 0x63, "f4": 0x76, "f5": 0x60, "f6": 0x61,
		"f7": 0x62, "f8": 0x64, "f9": 0x65, "f10": 0x6D, "f11": 0x67, "f12": 0x6F,
	}
	code, ok := table[k]
	return code, ok
}
