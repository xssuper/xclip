//go:build windows

package platwin

import (
	"log"
	"path/filepath"
	"strings"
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

	getForegroundWindow      func() uintptr
	getWindowThreadProcID    func(hwnd, pidOut uintptr) uint32
	getClassNameW            func(hwnd, buf uintptr) int32
	isWindowVisible          func(hwnd uintptr) int32
	getCurrentProcessID      func() uint32
	openProcess              func(access uint32, inherit int32, pid uint32) uintptr
	closeHandle              func(handle uintptr) int32
	queryFullProcessImage    func(handle uintptr, flags uint32, name uintptr, sizeOut *uint32) int32
	sendInput                func(count int32, inputs uintptr, size int32) uint32
	setWindowPos             func(hwnd, after uintptr, x, y, cx, cy uint32, flags uint32) int32
	openClipboard            func() int32
	closeClipboard           func() int32
	isClipboardFormatAvail   func(format uint32) int32
	getClipboardData         func(format uint32) uintptr
	getClipboardSequence     func() uint32
	getClipboardOwner        func() uintptr
	globalLock               func(handle uintptr) unsafe.Pointer
	globalUnlock             func(handle uintptr) uintptr
	globalSize               func(handle uintptr) uintptr
	createMutexW             func(mutexAttrs uintptr, initiallyOwned int32, name *uint16, createdOut *uint32) uintptr
	findWindowW              func(class, title *uint16) uintptr
	showWindow               func(hwnd uintptr, cmd int32) int32
	setForegroundWindow      func(hwnd uintptr) int32
	isIconic                 func(hwnd uintptr) int32
	getLastError             func() uint32
	getCurrentThreadID       func() uint32
	attachThreadInput        func(idAttach, idAttachTo uint32, attach int32) int32
	bringWindowToTop         func(hwnd uintptr) int32
	isWindow                 func(hwnd uintptr) int32
	getWindowTextW           func(hwnd uintptr, buf *uint16, max int32) int32
	createToolhelp32Snapshot func(flags, pid uint32) uintptr
	process32First           func(snapshot uintptr, entry *processEntry32) int32
	process32Next            func(snapshot uintptr, entry *processEntry32) int32
	enumWindowsRaw           func(proc uintptr, lParam uintptr) int32
)

// enumWindows walks every top-level window, calling fn for each; fn returning
// false stops the enumeration. EnumWindows wants a raw function pointer, so the
// Go func is registered through purego and its address passed across.
func enumWindows(fn func(hwnd uintptr) bool) {
	if enumWindowsRaw == nil {
		return
	}
	proc := purego.NewCallback(func(hwnd, _ uintptr) uintptr {
		if fn(hwnd) {
			return 1
		}
		return 0
	})
	enumWindowsRaw(proc, 0)
}

// processEntry32 is PROCESSENTRY32W: the snapshot row Process32First/Next fill.
// szExeFile is the image name (UTF-16); th32ProcessID is the process.
type processEntry32 struct {
	Size            uint32
	Usage           uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	Threads         uint32
	ParentProcessID uint32
	PriorityBase    int32
	Flags           uint32
	ExeFile         [260]uint16
}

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
	bind(&createToolhelp32Snapshot, kernel32, "CreateToolhelp32Snapshot")
	bind(&process32First, kernel32, "Process32FirstW")
	bind(&process32Next, kernel32, "Process32NextW")
	bind(&enumWindowsRaw, user32, "EnumWindows")
}

// errorAlreadyExists is what GetLastError reports when CreateMutexW finds the
// named mutex already held by another process.
const errorAlreadyExists = 183

// singleInstanceClassName is the window class viva registers every native
// window under; FindWindowW uses it to locate the first instance's window.
const singleInstanceClassName = "VivaNativeWindow"

// appTitle is the main window's title; mainWindowOf matches it to find the
// process's history window rather than a settings/sticker sub-window.
const appTitle = "XClip"

// singleInstanceMutexName is the named mutex that marks "an XClip is running".
const singleInstanceMutexName = "Local\\XClipSingleInstance"

// SingleInstance reports whether this process is the first XClip. When another
// instance already holds the named mutex, the existing window is brought to the
// front (un-minimised and foregrounded) and SingleInstance returns false, so
// Run can exit without opening a second window: two clipboard managers sharing
// one clipboard and one set of global hotkeys fight over both.
func SingleInstance() bool {
	// Identity is the PROCESS, not a window: viva registers every app's windows
	// under the one class "VivaNativeWindow", so FindWindow by class cannot tell
	// xclip's window from motty's (or any other viva app's) — with motty running,
	// xclip would find motty's window, decide an instance already exists, wake
	// the wrong window and exit without ever opening its own. Enumerate the
	// processes instead and look for another xclip.exe; that is unambiguous.
	me := getCurrentProcessID()
	if pid, hwnd := otherXClipProcess(me); hwnd != 0 {
		log.Printf("xclip: another xclip process (pid=%d) owns window hwnd=%d; waking it", pid, hwnd)
		wakeWindow(hwnd)
		return false
	}
	return true
}

// otherXClipProcess returns the pid and main-window hwnd of another running
// xclip.exe (pid != mine), or 0,0 when this is the only one. The window is the
// process's VivaNativeWindow whose title is the app name — the main window, not
// a settings/sticker sub-window — so waking it brings the history list back.
func otherXClipProcess(me uint32) (uint32, uintptr) {
	const th32csSnapshot = 2 // TH32CS_SNAPPROCESS
	snapshot := createToolhelp32Snapshot(th32csSnapshot, 0)
	if snapshot == ^uintptr(0) || snapshot == 0 {
		return 0, 0
	}
	defer closeHandle(snapshot)
	var entry processEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if process32First(snapshot, &entry) == 0 {
		return 0, 0
	}
	for {
		name := syscall.UTF16ToString(entry.ExeFile[:])
		if entry.ProcessID != me && strings.EqualFold(name, "xclip.exe") {
			if hwnd := mainWindowOf(entry.ProcessID); hwnd != 0 {
				return entry.ProcessID, hwnd
			}
		}
		if process32Next(snapshot, &entry) == 0 {
			break
		}
	}
	return 0, 0
}

// mainWindowOf finds the process's main window: a VivaNativeWindow whose title
// starts with the app name. The title carries the running version ("XClip
// 0.1.9"), so an exact match on "XClip" stopped hitting the moment the version
// went into the title and single-instance wake-up silently died — match on the
// prefix instead, and skip sub-windows (settings/sticker) by preferring a
// visible one.
func mainWindowOf(pid uint32) uintptr {
	titleBuf := make([]uint16, 256)
	var found, visible uintptr
	enumWindows(func(hwnd uintptr) bool {
		if isWindow(hwnd) == 0 {
			return true
		}
		var hp uint32
		getWindowThreadProcID(hwnd, uintptr(unsafe.Pointer(&hp)))
		if hp != pid {
			return true
		}
		var cls [256]uint16
		getClassNameW(hwnd, uintptr(unsafe.Pointer(&cls[0])))
		if strings.TrimRight(syscall.UTF16ToString(cls[:]), "\x00") != singleInstanceClassName {
			return true
		}
		t := syscall.UTF16ToString(titleBuf)
		if t == "" {
			getWindowTextW(hwnd, &titleBuf[0], int32(len(titleBuf)))
			t = syscall.UTF16ToString(titleBuf)
		}
		if !strings.HasPrefix(t, appTitle) {
			return true
		}
		if found == 0 {
			found = hwnd
		}
		if isWindowVisible(hwnd) != 0 {
			visible = hwnd
			return false
		}
		return true
	})
	if visible != 0 {
		return visible
	}
	return found
}

// wakeWindow shows and raises a hidden or minimised window of another process.
func wakeWindow(hwnd uintptr) {
	if isIconic(hwnd) != 0 {
		showWindow(hwnd, 9) // SW_RESTORE
	}
	showWindow(hwnd, 5) // SW_SHOW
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
	// The foreground switch is asynchronous: exiting the instant the request is
	// made can drop it. Give the window thread a beat before this process goes.
	time.Sleep(150 * time.Millisecond)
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
