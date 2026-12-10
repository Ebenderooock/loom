//go:build windows

package main

import (
	"context"
	_ "embed"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

//go:embed tray-icon.png
var trayIconPNG []byte

var (
	trayUser32       = windows.NewLazySystemDLL("user32.dll")
	trayShell32      = windows.NewLazySystemDLL("shell32.dll")
	trayKernel32     = windows.NewLazySystemDLL("kernel32.dll")
	trayDefWindow    = trayUser32.NewProc("DefWindowProcW")
	trayPostMessage  = trayUser32.NewProc("PostMessageW")
	trayDestroy      = trayUser32.NewProc("DestroyWindow")
	trayNotify       = trayShell32.NewProc("Shell_NotifyIconW")
	trayShellExecute = trayShell32.NewProc("ShellExecuteW")
)

const (
	trayCallback    = 0x8001
	trayWMClose     = 0x0010
	trayOpenMessage = 0x8002
)

type trayWindowClass struct {
	Size, Style             uint32
	Procedure               uintptr
	ClassExtra, WindowExtra int32
	Instance, Icon, Cursor  windows.Handle
	Background              windows.Handle
	MenuName, ClassName     *uint16
	SmallIcon               windows.Handle
}

type trayMessage struct {
	Window  windows.Handle
	ID      uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Point   struct{ X, Y int32 }
	Private uint32
}

type trayNotification struct {
	Size                uint32
	Window              windows.Handle
	ID, Flags, Callback uint32
	Icon                windows.Handle
	Tip                 [128]uint16
	State, StateMask    uint32
	Info                [256]uint16
	Version             uint32
	InfoTitle           [64]uint16
	InfoFlags           uint32
	GUID                windows.GUID
	BalloonIcon         windows.Handle
}

func trayWide(value string) *uint16 {
	// All callers use fixed labels, OS paths, or URLs already checked for NUL.
	pointer, err := windows.UTF16PtrFromString(value)
	if err != nil {
		panic(err)
	}
	return pointer
}

func showTrayError(err error) {
	message, convertErr := windows.UTF16PtrFromString(err.Error())
	if convertErr != nil {
		message = trayWide("Loom encountered an invalid Windows string. Check its logs.")
	}
	trayUser32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(message)),
		uintptr(unsafe.Pointer(trayWide("Loom"))), 0x10)
}

func openTrayTarget(target string) error {
	path, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	result, _, _ := trayShellExecute.Call(0, uintptr(unsafe.Pointer(trayWide("open"))),
		uintptr(unsafe.Pointer(path)), 0, 0, 1)
	if result <= 32 {
		return fmt.Errorf("open %q: Windows ShellExecute error %d", target, result)
	}
	return nil
}

func stopTrayWindow(class string) error {
	return postTrayAction(class, trayWMClose)
}

func postTrayAction(class string, message uintptr) error {
	window, _, _ := trayUser32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(trayWide(class))), 0)
	if window == 0 {
		return fmt.Errorf("no Loom tray window is available for this user; if it is starting or stopping, try again shortly")
	}
	result, _, err := trayPostMessage.Call(window, message, 0, 0)
	if result == 0 {
		return fmt.Errorf("send tray action: %w", err)
	}
	return nil
}

func hideOwnTrayConsole() {
	var processes [2]uint32
	count, _, _ := trayKernel32.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&processes[0])), 2)
	if count == 1 {
		window, _, _ := trayKernel32.NewProc("GetConsoleWindow").Call()
		if window != 0 {
			trayUser32.NewProc("ShowWindow").Call(window, 0)
		}
	}
}

func loadTrayIcon() (windows.Handle, error) {
	icon, _, err := trayUser32.NewProc("CreateIconFromResourceEx").Call(
		uintptr(unsafe.Pointer(&trayIconPNG[0])), uintptr(len(trayIconPNG)),
		1, 0x00030000, 32, 32, 0)
	if icon == 0 {
		return 0, fmt.Errorf("load Loom tray icon: %w", err)
	}
	return windows.Handle(icon), nil
}

func runTrayWindow(ctx context.Context, className, baseURL, logDir string, finished <-chan struct{}, cancel context.CancelFunc) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	classPointer := trayWide(className)
	instance, _, err := trayKernel32.NewProc("GetModuleHandleW").Call(0)
	if instance == 0 {
		return fmt.Errorf("load tray module: %w", err)
	}
	icon, err := loadTrayIcon()
	if err != nil {
		return err
	}
	defer trayUser32.NewProc("DestroyIcon").Call(uintptr(icon))
	restart, _, err := trayUser32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(trayWide("TaskbarCreated"))))
	if restart == 0 {
		return fmt.Errorf("register Explorer restart notification: %w", err)
	}
	var notification trayNotification
	var window windows.Handle
	var destroyed bool
	var callbackErr error
	addIcon := func() error {
		result, _, _ := trayNotify.Call(0, uintptr(unsafe.Pointer(&notification)))
		if result == 0 {
			return fmt.Errorf("Windows could not add the Loom tray icon; an interactive desktop with Explorer is required")
		}
		result, _, _ = trayNotify.Call(4, uintptr(unsafe.Pointer(&notification)))
		if result == 0 {
			trayNotify.Call(2, uintptr(unsafe.Pointer(&notification)))
			return fmt.Errorf("Windows could not enable keyboard-accessible tray notifications")
		}
		return nil
	}
	procedure := syscall.NewCallback(func(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr {
		switch message {
		case trayOpenMessage:
			if err := openTrayTarget(baseURL); err != nil {
				showTrayError(err)
			}
			return 0
		case uint32(restart):
			if err := addIcon(); err != nil {
				showTrayError(err)
			}
			return 0
		case trayCallback:
			switch uint32(lparam) & 0xffff {
			case 0x0400, 0x0401: // Shell selection or keyboard activation.
				if err := openTrayTarget(baseURL); err != nil {
					showTrayError(err)
				}
			case 0x0205, 0x007b: // Right click or keyboard context menu.
				if err := showTrayMenu(window, baseURL, logDir, cancel); err != nil {
					showTrayError(err)
				}
			}
			return 0
		case trayWMClose:
			cancel()
			trayDestroy.Call(hwnd)
			return 0
		case 0x0011: // WM_QUERYENDSESSION: allow sign-out, then handle WM_ENDSESSION.
			return 1
		case 0x0016:
			if wparam != 0 {
				cancel()
				trayDestroy.Call(hwnd)
			}
			return 0
		case 0x0002: // WM_DESTROY.
			destroyed = true
			trayUser32.NewProc("PostQuitMessage").Call(0)
			return 0
		}
		result, _, _ := trayDefWindow.Call(hwnd, uintptr(message), wparam, lparam)
		return result
	})
	class := trayWindowClass{Procedure: procedure, Instance: windows.Handle(instance), Icon: icon, SmallIcon: icon, ClassName: classPointer}
	class.Size = uint32(unsafe.Sizeof(class))
	registered, _, err := trayUser32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class)))
	if registered == 0 {
		return fmt.Errorf("register tray window: %w", err)
	}
	defer trayUser32.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(classPointer)), instance)
	handle, _, err := trayUser32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(classPointer)),
		uintptr(unsafe.Pointer(trayWide("Loom"))), 0, 0, 0, 0, 0, 0, 0, instance, 0)
	if handle == 0 {
		return fmt.Errorf("create tray window: %w", err)
	}
	window = windows.Handle(handle)
	defer func() {
		if !destroyed {
			trayDestroy.Call(handle)
		}
	}()
	notification = trayNotification{Window: window, ID: 1, Flags: 1 | 2 | 4 | 0x80, Callback: trayCallback, Icon: windows.Handle(icon), Version: 4}
	notification.Size = uint32(unsafe.Sizeof(notification))
	copy(notification.Tip[:], windows.StringToUTF16("Loom - runs as your signed-in user"))
	if err := addIcon(); err != nil {
		return err
	}
	defer trayNotify.Call(2, uintptr(unsafe.Pointer(&notification)))
	stopMonitor := make(chan struct{})
	defer close(stopMonitor)
	go func() {
		select {
		case <-ctx.Done():
		case <-finished:
		case <-stopMonitor:
			return
		}
		trayPostMessage.Call(handle, trayWMClose, 0, 0)
	}()
	for {
		var message trayMessage
		result, _, err := trayUser32.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(result) == -1 {
			callbackErr = fmt.Errorf("read tray message: %w", err)
			break
		}
		if result == 0 {
			break
		}
		trayUser32.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&message)))
		trayUser32.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&message)))
	}
	return callbackErr
}

func showTrayMenu(window windows.Handle, baseURL, logDir string, cancel context.CancelFunc) error {
	enabled, err := trayStartupEnabled()
	if err != nil {
		showTrayError(fmt.Errorf("read startup setting: %w", err))
	}
	menu, _, err := trayUser32.NewProc("CreatePopupMenu").Call()
	if menu == 0 {
		return fmt.Errorf("create tray menu: %w", err)
	}
	defer trayUser32.NewProc("DestroyMenu").Call(menu)
	for _, item := range []struct {
		id    uintptr
		label string
		flags uintptr
	}{
		{1, "Open Loom", 0},
		{2, "Open logs folder", 0},
		{3, "Start with Windows", func() uintptr {
			if enabled {
				return 8
			}
			return 0
		}()},
		{0, "", 0x0800},
		{4, "Quit Loom", 0},
	} {
		result, _, err := trayUser32.NewProc("AppendMenuW").Call(menu, item.flags, item.id, uintptr(unsafe.Pointer(trayWide(item.label))))
		if result == 0 {
			return fmt.Errorf("add tray menu item: %w", err)
		}
	}
	var point struct{ X, Y int32 }
	if result, _, err := trayUser32.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&point))); result == 0 {
		return fmt.Errorf("locate tray menu: %w", err)
	}
	trayUser32.NewProc("SetForegroundWindow").Call(uintptr(window))
	command, _, _ := trayUser32.NewProc("TrackPopupMenu").Call(menu, 0x0102,
		uintptr(point.X), uintptr(point.Y), 0, uintptr(window), 0)
	trayPostMessage.Call(uintptr(window), 0, 0, 0)
	switch command {
	case 1:
		return openTrayTarget(baseURL)
	case 2:
		return openTrayTarget(logDir)
	case 3:
		return setTrayStartup(!enabled)
	case 4:
		cancel()
		result, _, err := trayPostMessage.Call(uintptr(window), trayWMClose, 0, 0)
		if result == 0 {
			return fmt.Errorf("quit tray application: %w", err)
		}
	}
	return nil
}
