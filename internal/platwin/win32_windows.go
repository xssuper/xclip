//go:build windows

package platwin

import (
	"log"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Win32 gaps behind purego: user32 (foreground window, SendInput,
// SetWindowPos, clipboard) and kernel32/psapi (process image name).

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	getForegroundWindow    func() uintptr
	getWindowThreadProcID  func(hwnd, pidOut uintptr) uint32
	getClassNameW          func(hwnd, buf uintptr) int32
	isWindowVisible        func(hwnd uintptr) int32
	getCurrentProcessID    func() uint32
	openProcess            func(access uint32, inherit int32, pid uint32) uintptr
	closeHandle            func(handle uintptr) int32
	queryFullProcessImage  func(handle uintptr, flags uint32, name uintptr, sizeOut *uint32) int32
	sendInput              func(count int32, inputs uintptr, size int32) uint32
	setWindowPos           func(hwnd, after uintptr, x, y, cx, cy uint32, flags uint32) int32
	openClipboard          func() int32
	closeClipboard         func() int32
	isClipboardFormatAvail func(format uint32) int32
	getClipboardData       func(format uint32) uintptr
	getClipboardSequence   func() uint32
	getClipboardOwner      func() uintptr
	globalLock             func(handle uintptr) unsafe.Pointer
	globalUnlock           func(handle uintptr) uintptr
	globalSize             func(handle uintptr) uintptr
	createMutexW           func(mutexAttrs uintptr, initiallyOwned int32, name *uint16, createdOut *uint32) uintptr
	findWindowW            func(class, title *uint16) uintptr
	showWindow             func(hwnd uintptr, cmd int32) int32
	setForegroundWindow    func(hwnd uintptr) int32
	isIconic               func(hwnd uintptr) int32
	getLastError           func() uint32
	getCurrentThreadID     func() uint32
	attachThreadInput      func(idAttach, idAttachTo uint32, attach int32) int32
	bringWindowToTop       func(hwnd uintptr) int32
	isWindow               func(hwnd uintptr) int32
	getWindowTextW         func(hwnd uintptr, buf *uint16, max int32) int32
)

const (
	// process access: query limited information (granted for elevated procs)
	processQueryLimited = 0x1000
	processNameWin32    = 0x0
	// SetWindowPos: NOSIZE | NOZORDER | NOACTIVATE
	swPNoSize      = 0x1
	swPNoZOrder    = 0x2
	swPNoActivate  = 0x10
	keyeventfKeyup = 0x2
	vkControl      = 0x11
	vkV            = 0x56
)

// bind resolves one export into a Go func value: LazyDLL.NewProc gives the
// function pointer, purego.RegisterFunc wraps it for the caller's signature.
func bind(dst any, dll *syscall.LazyDLL, name string) {
	proc := dll.NewProc(name)
	purego.RegisterFunc(dst, proc.Addr())
}

func init() {
	bind(&getForegroundWindow, user32, "GetForegroundWindow")
	bind(&getWindowThreadProcID, user32, "GetWindowThreadProcessId")
	bind(&getClassNameW, user32, "GetClassNameW")
	bind(&getCurrentProcessID, kernel32, "GetCurrentProcessId")
	bind(&openProcess, kernel32, "OpenProcess")
	bind(&closeHandle, kernel32, "CloseHandle")
	bind(&queryFullProcessImage, kernel32, "QueryFullProcessImageNameW")
	bind(&sendInput, user32, "SendInput")
	bind(&setWindowPos, user32, "SetWindowPos")
	bind(&openClipboard, user32, "OpenClipboard")
	bind(&closeClipboard, user32, "CloseClipboard")
	bind(&isClipboardFormatAvail, user32, "IsClipboardFormatAvailable")
	bind(&getClipboardData, user32, "GetClipboardData")
	bind(&globalLock, kernel32, "GlobalLock")
	bind(&globalUnlock, kernel32, "GlobalUnlock")
	bind(&globalSize, kernel32, "GlobalSize")
	bind(&getClipboardSequence, user32, "GetClipboardSequenceNumber")
	bind(&getClipboardOwner, user32, "GetClipboardOwner")
	bind(&createMutexW, kernel32, "CreateMutexW")
	bind(&findWindowW, user32, "FindWindowW")
	bind(&showWindow, user32, "ShowWindow")
	bind(&setForegroundWindow, user32, "SetForegroundWindow")
	bind(&isIconic, user32, "IsIconic")
	bind(&getLastError, kernel32, "GetLastError")
	bind(&getCurrentThreadID, kernel32, "GetCurrentThreadId")
	bind(&attachThreadInput, user32, "AttachThreadInput")
	bind(&bringWindowToTop, user32, "BringWindowToTop")
	bind(&isWindow, user32, "IsWindow")
	bind(&getWindowTextW, user32, "GetWindowTextW")
}

// errorAlreadyExists is what GetLastError reports when CreateMutexW finds the
// named mutex already held by another process.
const errorAlreadyExists = 183

// singleInstanceClassName is the window class viva registers every native
// window under; FindWindowW uses it to locate the first instance's window.
const singleInstanceClassName = "VivaNativeWindow"

// singleInstanceMutexName is the named mutex that marks "an XClip is running".
const singleInstanceMutexName = "Local\\XClipSingleInstance"

// SingleInstance reports whether this process is the first XClip. When another
// instance already holds the named mutex, the existing window is brought to the
// front (un-minimised and foregrounded) and SingleInstance returns false, so
// Run can exit without opening a second window: two clipboard managers sharing
// one clipboard and one set of global hotkeys fight over both.
func SingleInstance() bool {
	// Probe for an existing window FIRST: the named mutex alone is unreliable
	// here because purego's RegisterFunc thunk can reset the thread's last-error
	// before GetLastError reads it (ERROR_ALREADY_EXISTS never surfaced). A live
	// VivaNativeWindow from another process is the ground truth.
	class, _ := syscall.UTF16PtrFromString(singleInstanceClassName)
	if hwnd := findWindowW(class, nil); hwnd != 0 {
		log.Printf("xclip: found an existing %s window (hwnd=%d); waking it", singleInstanceClassName, hwnd)
		// The first instance hides to the tray on close, so its window is often
		// HIDDEN, not merely minimised: SW_RESTORE alone leaves a hidden window
		// hidden (the "shortcut does nothing" symptom). Show it explicitly, and
		// restore it too when it was minimised.
		// Restore first (a minimised window needs SW_RESTORE), then show: the
		// order matters — SW_SHOW on a minimised window leaves it minimised.
		if isIconic(hwnd) != 0 {
			showWindow(hwnd, 9) // SW_RESTORE
		}
		showWindow(hwnd, 5) // SW_SHOW
		// SetForegroundWindow alone is refused by the foreground lock when this
		// process is in the background (the second instance always is): the old
		// window gets shown but never raised, so the shortcut still looks dead.
		// Attach this thread's input queue to the window's thread, take the
		// foreground, then detach — the standard force-raise. Ask twice: the lock
		// sometimes accepts only the second call once the attach is in place.
		myThread := getCurrentThreadID()
		targetThread := getWindowThreadProcID(hwnd, 0)
		attached := targetThread != 0 && targetThread != myThread
		if attached {
			attachThreadInput(myThread, targetThread, 1)
		}
		setForegroundWindow(hwnd)
		bringWindowToTop(hwnd)
		setForegroundWindow(hwnd)
		if attached {
			attachThreadInput(myThread, targetThread, 0)
		}
		// The foreground switch is asynchronous: exiting the instant the request
		// is made can drop it. Give the window thread a beat to take the
		// foreground before this process goes away.
		time.Sleep(150 * time.Millisecond)
		// Diagnose: is the window still alive, and did the wake make it visible?
		// A zombie hwnd (its process gone) reports IsWindow=0 and the wake does
		// nothing — that is the "shortcut does nothing with no process around"
		// case. A live but still-hidden window means the show/raise was refused.
		alive := isWindow(hwnd) != 0
		visible := showWindow(hwnd, 5) // SW_SHOW again; its return is the prior state
		title := make([]uint16, 64)
		getWindowTextW(hwnd, &title[0], 64)
		titleStr := syscall.UTF16ToString(title)
		log.Printf("xclip: wake result: hwnd=%d alive=%v visibleBefore=%v title=%q", hwnd, alive, visible, titleStr)
		return false
	}
	name, _ := syscall.UTF16PtrFromString(singleInstanceMutexName)
	// The handle is kept for the process's life (a collected mutex could be
	// released and let a third instance in); storing it package-wide does that.
	singleInstanceMutex = createMutexW(0, 0, name, nil)
	return true
}

// singleInstanceMutex keeps the named mutex's handle alive for the process's
// life; without it the mutex could be collected and a third instance admitted.
var singleInstanceMutex uintptr

// ClipboardSequence reports the platform's clipboard change counter (XClip's
// GetClipboardSequenceNumber dedup). 0 when unavailable.
func ClipboardSequence() int64 { return int64(getClipboardSequence()) }

// ClipboardOwnerHWND reports the window that last wrote the clipboard.
func ClipboardOwnerHWND() uintptr { return getClipboardOwner() }

func currentPlatform() Platform {
	return Platform{
		Foreground: winForeground{},
		Paste:      winPaste{},
		Mover:      winMover{},
		HTML:       winHTMLReader{},
	}
}

// systemFocusClasses are the shell surfaces XClip's window_tracker filters
// out (window_tracker.rs is_system_focus_window).
var systemFocusClasses = map[string]bool{
	"Shell_TrayWnd":            true,
	"Shell_SecondaryTrayWnd":   true,
	"TrayNotifyWnd":            true,
	"NotifyIconOverflowWindow": true,
	"ReBarWindow32":            true,
	"MSTaskSwWClass":           true,
	"Button":                   true,
	"ImmersiveLauncher":        true,
	"ShellExperienceHost":      true,
	"TaskSwitcherWnd":          true,
	"MultitaskingViewFrame":    true,
}

type winForeground struct{}

func (winForeground) Source() (string, string, bool) {
	// XClip's priority: the clipboard's owner (the app that wrote it) first —
	// the user may have switched windows since the copy — then the
	// foreground window.
	if name, path, ok := sourceFromHWND(getClipboardOwner()); ok {
		return name, path, true
	}
	return sourceFromHWND(getForegroundWindow())
}

// sourceFromHWND resolves a window to its process image, skipping our own
// windows and the shell's system surfaces.
func sourceFromHWND(hwnd uintptr) (string, string, bool) {
	if hwnd == 0 {
		return "", "", false
	}
	var pid uint32
	getWindowThreadProcID(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 || pid == getCurrentProcessID() {
		return "", "", false
	}
	var buf [256]uint16
	n := getClassNameW(hwnd, uintptr(unsafe.Pointer(&buf[0])))
	if n > 0 {
		class := syscall.UTF16ToString(buf[:n])
		if systemFocusClasses[class] {
			return "", "", false
		}
	}
	name, path := processImage(pid)
	if path == "" {
		return "", "", false
	}
	return name, path, true
}

func processImage(pid uint32) (string, string) {
	handle := openProcess(processQueryLimited, 0, pid)
	if handle == 0 {
		return "", ""
	}
	defer closeHandle(handle)
	var buf [1024]uint16
	size := uint32(len(buf))
	if queryFullProcessImage(handle, processNameWin32, uintptr(unsafe.Pointer(&buf[0])), &size) == 0 || size == 0 {
		return "", ""
	}
	full := syscall.UTF16ToString(buf[:size])
	return filepath.Base(full), full
}

type winPaste struct{}

// keybdInput is WIN32's KEYBDINPUT; input is WIN32's INPUT with the
// keyboard member (type 1 = INPUT_KEYBOARD).
type keybdInput struct {
	VK    uint16
	Scan  uint16
	Flags uint32
	Time  uint32
	Extra uintptr
}

// inputRecord mirrors C's INPUT: type (4) + union (36, sized by MOUSEINPUT
// on win64 so the whole struct is 40 bytes). The Go keybdInput alone is 24
// bytes; Pad completes the union to C's size — without it SendInput rejects
// cbSize=32 and sends nothing.
type inputRecord struct {
	Type uint32
	_    uint32
	KI   keybdInput
	Pad  [8]byte
}

func (winPaste) Paste(ctrlKey bool) error {
	var inputs []inputRecord
	if ctrlKey {
		inputs = append(inputs, inputRecord{Type: 1, KI: keybdInput{VK: vkControl}})
	}
	inputs = append(inputs,
		inputRecord{Type: 1, KI: keybdInput{VK: vkV}},
		inputRecord{Type: 1, KI: keybdInput{VK: vkV, Flags: keyeventfKeyup}})
	if ctrlKey {
		inputs = append(inputs, inputRecord{Type: 1, KI: keybdInput{VK: vkControl, Flags: keyeventfKeyup}})
	}
	// SendInput's third argument is the size of ONE input structure.
	sendInput(int32(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), int32(unsafe.Sizeof(inputs[0])))
	return nil
}

type winMover struct{}

func (winMover) MoveTo(hwnd uintptr, x, y int) {
	if hwnd == 0 {
		return
	}
	setWindowPos(hwnd, 0, uint32(x), uint32(y), 0, 0, swPNoSize|swPNoZOrder|swPNoActivate)
}

type winHTMLReader struct{}

func (winHTMLReader) ReadHTML() (string, bool) {
	if openClipboard() == 0 {
		return "", false
	}
	defer closeClipboard()
	format := registeredHTMLFormat()
	if format == 0 || isClipboardFormatAvail(format) == 0 {
		return "", false
	}
	handle := getClipboardData(format)
	if handle == 0 {
		return "", false
	}
	ptr := globalLock(handle)
	if ptr == nil {
		return "", false
	}
	defer globalUnlock(handle)
	size := globalSize(handle)
	if size == 0 {
		return "", false
	}
	// GlobalLock returns the locked memory's address as a live pointer; the
	// slice reads it directly. The memory stays locked for the duration.
	block := unsafe.Slice((*byte)(ptr), size)
	return ParseCFHTML(block)
}

var htmlFormatCache struct {
	once bool
	id   uint32
}

func registeredHTMLFormat() uint32 {
	if htmlFormatCache.once {
		return htmlFormatCache.id
	}
	htmlFormatCache.once = true
	name, _ := syscall.UTF16PtrFromString("HTML Format")
	var registerClipboardFormat func(*uint16) uint32
	bind(&registerClipboardFormat, user32, "RegisterClipboardFormatW")
	htmlFormatCache.id = registerClipboardFormat(name)
	return htmlFormatCache.id
}
