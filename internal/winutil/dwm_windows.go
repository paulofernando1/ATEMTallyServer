//go:build windows

package winutil

import (
	"os"
	"syscall"
	"unsafe"
)

var (
	user32                       = syscall.NewLazyDLL("user32.dll")
	dwmapi                       = syscall.NewLazyDLL("dwmapi.dll")
	procFindWindowW              = user32.NewProc("FindWindowW")
	procEnumWindows              = user32.NewProc("EnumWindows")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procGetWindow                = user32.NewProc("GetWindow")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procDwmSetWindowAttr         = dwmapi.NewProc("DwmSetWindowAttribute")
)

const (
	gwOwner uintptr = 4

	dwmwaUseImmersiveDarkMode = 20
	dwmwaWindowCornerPref     = 33
	dwmwaBorderColor          = 34
	dwmwaCaptionColor         = 35
	dwmwaTextColor            = 36

	dwmwcpRound = 2
)

type hwndSearchState struct {
	pid      uint32
	found    uintptr
	fallback uintptr
}

var enumWindowsCallback = syscall.NewCallback(func(hwnd uintptr, lparam uintptr) uintptr {
	state := (*hwndSearchState)(unsafe.Pointer(lparam))
	var pid uint32
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid != state.pid {
		return 1
	}
	owner, _, _ := procGetWindow.Call(hwnd, gwOwner)
	if owner != 0 {
		return 1
	}
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	if vis != 0 {
		state.found = hwnd
		return 0
	}
	if state.fallback == 0 {
		state.fallback = hwnd
	}
	return 1
})

func rgbColorRef(r, g, b uint8) uint32 {
	return uint32(r) | (uint32(g) << 8) | (uint32(b) << 16)
}

func findAppHWND(_ string) uintptr {
	state := hwndSearchState{pid: uint32(os.Getpid())}
	_, _, _ = procEnumWindows.Call(enumWindowsCallback, uintptr(unsafe.Pointer(&state)))
	if state.found != 0 {
		return state.found
	}
	if state.fallback != 0 {
		return state.fallback
	}
	titlePtr, err := syscall.UTF16PtrFromString("Tally Server Pro")
	if err == nil {
		hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(titlePtr)))
		if hwnd != 0 {
			return hwnd
		}
	}
	return 0
}

// ApplyWindowTheme updates Windows 10/11 DWM attributes (immersive dark mode, rounded corners, and border color).
func ApplyWindowTheme(windowClassName string, darkMode bool) {
	hwnd := findAppHWND(windowClassName)
	if hwnd == 0 {
		return
	}

	var darkVal int32
	if darkMode {
		darkVal = 1
	}
	_, _, _ = procDwmSetWindowAttr.Call(
		hwnd,
		dwmwaUseImmersiveDarkMode,
		uintptr(unsafe.Pointer(&darkVal)),
		unsafe.Sizeof(darkVal),
	)

	cornerPref := int32(dwmwcpRound)
	_, _, _ = procDwmSetWindowAttr.Call(
		hwnd,
		dwmwaWindowCornerPref,
		uintptr(unsafe.Pointer(&cornerPref)),
		unsafe.Sizeof(cornerPref),
	)

	var borderColor uint32
	var captionColor uint32
	var textColor uint32
	if darkMode {
		borderColor = rgbColorRef(39, 39, 42)   // #27272a
		captionColor = rgbColorRef(18, 18, 20)  // #121214
		textColor = rgbColorRef(244, 244, 245)  // #f4f4f5
	} else {
		borderColor = rgbColorRef(203, 213, 225) // #cbd5e1
		captionColor = rgbColorRef(228, 228, 231) // #e4e4e7
		textColor = rgbColorRef(9, 9, 11)         // #09090b
	}

	_, _, _ = procDwmSetWindowAttr.Call(hwnd, dwmwaBorderColor, uintptr(unsafe.Pointer(&borderColor)), unsafe.Sizeof(borderColor))
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, dwmwaCaptionColor, uintptr(unsafe.Pointer(&captionColor)), unsafe.Sizeof(captionColor))
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, dwmwaTextColor, uintptr(unsafe.Pointer(&textColor)), unsafe.Sizeof(textColor))
}
