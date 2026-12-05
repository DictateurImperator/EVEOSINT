package main

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

var user32 = syscall.NewLazyDLL("user32.dll")
var gdi32 = syscall.NewLazyDLL("gdi32.dll")
var kernel32 = syscall.NewLazyDLL("kernel32.dll")
var activeNative *nativeWindow

type winPoint struct{ X, Y int32 }
type winRect struct{ Left, Top, Right, Bottom int32 }
type winMessage struct {
	Hwnd    uintptr
	Message uint32
	Wparam  uintptr
	Lparam  uintptr
	Time    uint32
	Point   winPoint
	Private uint32
}
type winClass struct {
	Size, Style                        uint32
	Proc                               uintptr
	ClassExtra, WindowExtra            int32
	Instance, Icon, Cursor, Background uintptr
	Menu, Name                         *uint16
	SmallIcon                          uintptr
}
type winPaint struct {
	DC                 uintptr
	Erase              int32
	Rect               winRect
	Restore, IncUpdate int32
	Reserved           [32]byte
}
type winMinMax struct{ Reserved, MaxSize, MaxPosition, MinTrack, MaxTrack winPoint }
type nativeWindow struct {
	desktop     *Desktop
	hwnd        uintptr
	dpi         int
	view        screenModel
	scene       scene
	fonts       map[int]uintptr
	results     chan error
	icon        uintptr
	scanResults chan catalogResponse
	scanCancel  context.CancelFunc
	catalog     Catalog
}

const finishedMessage = 0x8001
const catalogMessage = 0x8002

type catalogResponse struct {
	Catalog Catalog
	Error   error
}

func rgb(c uint32) uintptr             { return uintptr((c&255)<<16 | (c & 0xFF00) | (c>>16)&255) }
func (n *nativeWindow) px(v int) int32 { return int32((v*n.dpi + 48) / 96) }

//go:uintptrescapes
func callUser(name string, args ...uintptr) uintptr {
	r, _, _ := user32.NewProc(name).Call(args...)
	return r
}

//go:uintptrescapes
func callGDI(name string, args ...uintptr) uintptr {
	r, _, _ := gdi32.NewProc(name).Call(args...)
	return r
}
func showAppError(message string) {
	callUser("MessageBoxW", 0, uintptr(unsafe.Pointer(wide(message))), uintptr(unsafe.Pointer(wide("EVEOSINT Companion"))), 0x10)
}
func (n *nativeWindow) invalidate() { callUser("InvalidateRect", n.hwnd, 0, 0) }
func (n *nativeWindow) poll() {
	n.view.Status = n.desktop.reader.snapshot()
	n.view.Folder = n.desktop.info()["folder"].(string)
	n.view.Choices = n.desktop.choices()
	n.view.SSORequired = true
	n.view.SSO = n.desktop.ssoView()
	n.view.Catalog = authorizedCatalog(n.catalog, n.view.SSO.Characters)
	n.view.SelectedFiles, n.view.SelectedCharacters = n.view.Catalog.matching(n.view.Choices)
	n.invalidate()
}
func (n *nativeWindow) focusNext(back bool) {
	ids := []string{}
	for _, h := range n.scene.Hits {
		if h.Enabled {
			ids = append(ids, h.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	index := -1
	for i, id := range ids {
		if id == n.view.Focus {
			index = i
		}
	}
	if back {
		index--
		if index < 0 {
			index = len(ids) - 1
		}
	} else {
		index = (index + 1) % len(ids)
	}
	n.view.Focus = ids[index]
	n.invalidate()
}
func (n *nativeWindow) scan() {
	if n.view.Scanning {
		return
	}
	n.view.Scanning = true
	n.view.Error = ""
	ctx, cancel := context.WithCancel(context.Background())
	n.scanCancel = cancel
	folder := n.desktop.info()["folder"].(string)
	go func() {
		catalog, err := scanCatalog(ctx, folder)
		n.scanResults <- catalogResponse{catalog, err}
		callUser("PostMessageW", n.hwnd, catalogMessage, 0, 0)
	}()
	n.poll()
}
func (n *nativeWindow) saveChoices(s Selection) {
	if err := n.desktop.setChoices(s); err != nil {
		n.view.Error = err.Error()
	} else {
		n.view.Error = ""
	}
	n.poll()
}
func (n *nativeWindow) activate(id string) {
	if n.view.Busy || n.view.Closing {
		return
	}
	choices := n.desktop.choices()
	if strings.HasPrefix(id, "character:") {
		n.saveChoices(toggleCharacter(choices, strings.TrimPrefix(id, "character:"), n.view.Catalog.Characters))
		return
	}
	switch id {
	case "companion_update":
		if err := openSSOBrowser(companionDownloadPage); err != nil {
			n.view.Error = err.Error()
		}
	case "sso_connect":
		n.desktop.connectSSO()
	case "sso_disconnect":
		n.desktop.disconnectSSO()
	case "meter_previous":
		n.view.MeterCharacter = nextMeterCharacter(n.view, -1)
	case "meter_next":
		n.view.MeterCharacter = nextMeterCharacter(n.view, 1)
	case "browse":
		if n.view.Status.Running || n.view.Scanning {
			return
		}
		if path := browseFolder(n.hwnd); path != "" {
			n.desktop.mu.Lock()
			n.desktop.folder = path
			n.desktop.mu.Unlock()
			if err := n.desktop.persist(); err != nil {
				n.view.Error = err.Error()
			} else {
				n.view.CharacterScroll = 0
				n.scan()
			}
		}
	case "refresh_catalog":
		n.scan()
	case "all_characters":
		choices.All = !choices.All
		choices.Characters = nil
		n.saveChoices(choices)
	case "include_history":
		choices.IncludeHistory = !choices.IncludeHistory
		n.saveChoices(choices)
	case "toggle":
		n.view.Error = ""
		if n.view.Status.Running {
			n.view.Busy = true
			go func() {
				n.desktop.reader.stop()
				n.results <- nil
				callUser("PostMessageW", n.hwnd, finishedMessage, 0, 0)
			}()
		} else {
			if err := choices.valid(); err != nil {
				n.view.Error = err.Error()
				break
			}
			count, _ := n.view.Catalog.matching(choices)
			if choices.IncludeHistory && count == 0 {
				n.view.Error = "No files match this selection"
				break
			}
			if err := n.desktop.start(n.desktop.info()["folder"].(string), false); err != nil {
				n.view.Error = err.Error()
			} else {
				n.view.Setup = false
			}
		}
	}
	n.poll()
}
func (n *nativeWindow) close() {
	if n.view.Closing {
		return
	}
	n.view.Closing = true
	n.desktop.cancelSSO()
	if n.scanCancel != nil {
		n.scanCancel()
	}
	n.invalidate()
	if n.view.Busy {
		return
	} // The in-flight stop will close the window when it completes.
	n.view.Busy = true
	go func() {
		n.desktop.reader.stop()
		n.results <- nil
		callUser("PostMessageW", n.hwnd, finishedMessage, 0, 0)
	}()
}
func nativeProcedure(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr {
	n := activeNative
	if n == nil {
		return callUser("DefWindowProcW", hwnd, uintptr(message), wparam, lparam)
	}
	if n.hwnd == 0 {
		n.hwnd = hwnd
	}
	switch message {
	case 0x14:
		return 1 // WM_ERASEBKGND: the buffered renderer paints the complete client area.
	case 0x0F:
		n.render()
		return 0
	case 0x05:
		n.invalidate()
		return 0
	case 0x113:
		n.poll()
		return 0
	case 0x24:
		limits := (*winMinMax)(unsafe.Pointer(lparam))
		limits.MinTrack = winPoint{n.px(920), n.px(700)}
		return 0
	case 0x02E0:
		n.dpi = int(wparam & 0xFFFF)
		if n.dpi == 0 {
			n.dpi = 96
		}
		for _, font := range n.fonts {
			callGDI("DeleteObject", font)
		}
		n.fonts = map[int]uintptr{}
		r := (*winRect)(unsafe.Pointer(lparam))
		callUser("SetWindowPos", hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), 0x14)
		return 0
	case 0x200:
		x, y := int(int16(lparam&0xFFFF))*96/n.dpi, int(int16((lparam>>16)&0xFFFF))*96/n.dpi
		hover := ""
		for _, h := range n.scene.Hits {
			if h.Enabled && h.Box.contains(x, y) {
				hover = h.ID
				break
			}
		}
		if hover != n.view.Hover {
			n.view.Hover = hover
			n.invalidate()
		}
		cursor := uintptr(32512)
		if hover != "" {
			cursor = 32649
		}
		callUser("SetCursor", callUser("LoadCursorW", 0, cursor))
		return 0
	case 0x202:
		x, y := int(int16(lparam&0xFFFF))*96/n.dpi, int(int16((lparam>>16)&0xFFFF))*96/n.dpi
		for _, h := range n.scene.Hits {
			if h.Enabled && h.Box.contains(x, y) {
				n.view.Focus = h.ID
				n.activate(h.ID)
				break
			}
		}
		return 0
	case 0x20A:
		steps := int(int16(wparam>>16)) / 120
		if n.view.Setup {
			n.view.CharacterScroll = min(n.scene.MaxCharacterScroll, max(0, n.view.CharacterScroll-steps*2))
		} else {
			n.view.Scroll = min(n.scene.MaxScroll, max(0, n.view.Scroll-steps*3))
		}
		n.invalidate()
		return 0
	case 0x100:
		switch wparam {
		case 9:
			n.focusNext(callUser("GetKeyState", 16)&0x8000 != 0)
		case 13, 32:
			for _, h := range n.scene.Hits {
				if h.Enabled && h.ID == n.view.Focus {
					n.activate(h.ID)
					break
				}
			}
		case 38:
			if n.view.Setup {
				n.view.CharacterScroll = max(0, n.view.CharacterScroll-1)
			} else {
				n.view.Scroll = max(0, n.view.Scroll-1)
			}
			n.invalidate()
		case 40:
			if n.view.Setup {
				n.view.CharacterScroll = min(n.scene.MaxCharacterScroll, n.view.CharacterScroll+1)
			} else {
				n.view.Scroll = min(n.scene.MaxScroll, n.view.Scroll+1)
			}
			n.invalidate()
		case 33:
			if n.view.Setup {
				n.view.CharacterScroll = max(0, n.view.CharacterScroll-max(1, n.scene.CharacterRows))
			} else {
				n.view.Scroll = max(0, n.view.Scroll-max(1, n.scene.Rows))
			}
			n.invalidate()
		case 34:
			if n.view.Setup {
				n.view.CharacterScroll = min(n.scene.MaxCharacterScroll, n.view.CharacterScroll+max(1, n.scene.CharacterRows))
			} else {
				n.view.Scroll = min(n.scene.MaxScroll, n.view.Scroll+max(1, n.scene.Rows))
			}
			n.invalidate()
		case 36:
			n.view.Scroll = 0
			n.invalidate()
		case 35:
			n.view.Scroll = n.scene.MaxScroll
			n.invalidate()
		default:
			return callUser("DefWindowProcW", hwnd, uintptr(message), wparam, lparam)
		}
		return 0
	case finishedMessage:
		<-n.results
		n.view.Busy = false
		if n.view.Closing {
			callUser("DestroyWindow", hwnd)
		} else {
			n.view.Setup = true
			n.poll()
		}
		return 0
	case catalogMessage:
		result := <-n.scanResults
		n.view.Scanning = false
		n.catalog = result.Catalog
		if result.Error != nil && result.Error != context.Canceled {
			n.view.Error = result.Error.Error()
		}
		n.poll()
		return 0
	case 0x10:
		n.close()
		return 0
	case 0x02:
		callUser("KillTimer", hwnd, 1)
		callUser("PostQuitMessage", 0)
		return 0
	}
	return callUser("DefWindowProcW", hwnd, uintptr(message), wparam, lparam)
}
func (n *nativeWindow) font(size int, bold bool) uintptr {
	key := size * 2
	if bold {
		key++
	}
	if f := n.fonts[key]; f != 0 {
		return f
	}
	weight := uintptr(400)
	if bold {
		weight = 600
	}
	f := callGDI("CreateFontW", uintptr(-n.px(size)), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide("Segoe UI"))))
	n.fonts[key] = f
	return f
}
func (n *nativeWindow) draw(dc uintptr, p paint) {
	if p.Box.W <= 0 || p.Box.H <= 0 {
		return
	}
	r := winRect{n.px(p.Box.X), n.px(p.Box.Y), n.px(p.Box.X + p.Box.W), n.px(p.Box.Y + p.Box.H)}
	if p.Kind == "text" {
		previous := callGDI("SelectObject", dc, n.font(p.Size, p.Bold))
		defer callGDI("SelectObject", dc, previous)
		callGDI("SetBkMode", dc, 1)
		callGDI("SetTextColor", dc, rgb(p.Color))
		flags := uintptr(0x20 | 0x04 | 0x8000 | 0x0800) // single line, vertically centred, ellipsis, literal ampersands
		if p.Align == 1 {
			flags |= 1
		} else if p.Align == 2 {
			flags |= 2
		}
		value := strings.ReplaceAll(strings.ReplaceAll(p.Text, "\r", " "), "\n", " ")
		ptr, e := syscall.UTF16PtrFromString(value)
		if e != nil {
			return
		}
		callUser("DrawTextW", dc, uintptr(unsafe.Pointer(ptr)), ^uintptr(0), uintptr(unsafe.Pointer(&r)), flags)
		return
	}
	brush := callGDI("GetStockObject", 5)
	if p.Color != 0 {
		brush = callGDI("CreateSolidBrush", rgb(p.Color))
		defer callGDI("DeleteObject", brush)
	}
	pen := callGDI("GetStockObject", 8)
	if p.Border != 0 {
		pen = callGDI("CreatePen", 0, uintptr(max(1, int(n.px(1)))), rgb(p.Border))
		defer callGDI("DeleteObject", pen)
	}
	oldBrush := callGDI("SelectObject", dc, brush)
	oldPen := callGDI("SelectObject", dc, pen)
	if p.Radius > 0 {
		callGDI("RoundRect", dc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom), uintptr(n.px(p.Radius*2)), uintptr(n.px(p.Radius*2)))
	} else {
		callGDI("Rectangle", dc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom))
	}
	callGDI("SelectObject", dc, oldBrush)
	callGDI("SelectObject", dc, oldPen)
}
func (n *nativeWindow) render() {
	var ps winPaint
	dc := callUser("BeginPaint", n.hwnd, uintptr(unsafe.Pointer(&ps)))
	if dc == 0 {
		return
	}
	defer callUser("EndPaint", n.hwnd, uintptr(unsafe.Pointer(&ps)))
	var r winRect
	callUser("GetClientRect", n.hwnd, uintptr(unsafe.Pointer(&r)))
	width, height := int(r.Right-r.Left), int(r.Bottom-r.Top)
	if width <= 0 || height <= 0 {
		return
	}
	n.view.Width = width * 96 / n.dpi
	n.view.Height = height * 96 / n.dpi
	n.scene = buildScreen(n.view)
	n.view.Scroll = min(n.view.Scroll, n.scene.MaxScroll)
	buffer := callGDI("CreateCompatibleDC", dc)
	bitmap := callGDI("CreateCompatibleBitmap", dc, uintptr(width), uintptr(height))
	if buffer == 0 || bitmap == 0 {
		if buffer != 0 {
			callGDI("DeleteDC", buffer)
		}
		if bitmap != 0 {
			callGDI("DeleteObject", bitmap)
		}
		for _, p := range n.scene.Draw {
			n.draw(dc, p)
		}
		return
	}
	old := callGDI("SelectObject", buffer, bitmap)
	for _, p := range n.scene.Draw {
		n.draw(buffer, p)
	}
	callGDI("BitBlt", dc, 0, 0, uintptr(width), uintptr(height), buffer, 0, 0, 0x00CC0020)
	callGDI("SelectObject", buffer, old)
	callGDI("DeleteObject", bitmap)
	callGDI("DeleteDC", buffer)
}
func nativeIcon() uintptr {
	pixels := make([]byte, 32*32*4)
	mask := make([]byte, 32*4)
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			dx, dy := max(0, 7-min(x, 31-x)), max(0, 7-min(y, 31-y))
			if dx*dx+dy*dy > 49 {
				continue
			}
			c := uint32(0x142F4B)
			if x >= 9 && x < 13 && y >= 7 && y < 25 || x >= 13 && x < 24 && (y >= 7 && y < 11 || y >= 14 && y < 18 || y >= 21 && y < 25) {
				c = cyan
			}
			i := (y*32 + x) * 4
			pixels[i] = byte(c)
			pixels[i+1] = byte(c >> 8)
			pixels[i+2] = byte(c >> 16)
			pixels[i+3] = 255
		}
	}
	return callUser("CreateIcon", 0, 32, 32, 1, 32, uintptr(unsafe.Pointer(&mask[0])), uintptr(unsafe.Pointer(&pixels[0])))
}
func runDesktop(d *Desktop) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	aware := user32.NewProc("SetProcessDpiAwarenessContext")
	modernDPI := false
	if aware.Find() == nil {
		result, _, _ := aware.Call(^uintptr(3))
		modernDPI = result != 0
	}
	if !modernDPI {
		fallback := user32.NewProc("SetProcessDPIAware")
		if fallback.Find() == nil {
			fallback.Call()
		}
	}
	dc := callUser("GetDC", 0)
	dpi := int(callGDI("GetDeviceCaps", dc, 88))
	callUser("ReleaseDC", 0, dc)
	dpiProc := user32.NewProc("GetDpiForSystem")
	if dpiProc.Find() == nil {
		v, _, _ := dpiProc.Call()
		if v > 0 {
			dpi = int(v)
		}
	}
	if dpi <= 0 {
		dpi = 96
	}
	n := &nativeWindow{desktop: d, dpi: dpi, fonts: map[int]uintptr{}, results: make(chan error, 1), scanResults: make(chan catalogResponse, 1)}
	activeNative = n
	defer func() {
		activeNative = nil
		for _, f := range n.fonts {
			callGDI("DeleteObject", f)
		}
		if n.icon != 0 {
			callUser("DestroyIcon", n.icon)
		}
	}()
	instance, _, _ := kernel32.NewProc("GetModuleHandleW").Call(0)
	n.icon = nativeIcon()
	className := wide("EVEOSINTCompanionNative" + companionVersion)
	cls := winClass{Proc: syscall.NewCallback(nativeProcedure), Instance: instance, Icon: n.icon, SmallIcon: n.icon, Cursor: callUser("LoadCursorW", 0, 32512), Name: className}
	cls.Size = uint32(unsafe.Sizeof(cls))
	atom, _, e := user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&cls)))
	if atom == 0 {
		return fmt.Errorf("window registration failed: %v", e)
	}
	var work winRect
	callUser("SystemParametersInfoW", 0x30, 0, uintptr(unsafe.Pointer(&work)), 0)
	width, height := n.px(1180), n.px(820)
	if work.Right > work.Left {
		width = int32(min(int(width), int(work.Right-work.Left)-24))
		height = int32(min(int(height), int(work.Bottom-work.Top)-24))
	}
	x, y := work.Left+(work.Right-work.Left-width)/2, work.Top+(work.Bottom-work.Top-height)/2
	hwnd, _, e := user32.NewProc("CreateWindowExW").Call(0x40000, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(wide("EVEOSINT Companion · Combat logs · "+companionVersion))), 0x00CF0000, uintptr(x), uintptr(y), uintptr(width), uintptr(height), 0, 0, instance, 0)
	if hwnd == 0 {
		return fmt.Errorf("window creation failed: %v", e)
	}
	n.hwnd = hwnd
	dwm := syscall.NewLazyDLL("dwmapi.dll")
	if dwm.Load() == nil {
		p := dwm.NewProc("DwmSetWindowAttribute")
		if p.Find() == nil {
			dark := uint32(1)
			p.Call(hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4)
			p.Call(hwnd, 19, uintptr(unsafe.Pointer(&dark)), 4)
			corners := uint32(2)
			p.Call(hwnd, 33, uintptr(unsafe.Pointer(&corners)), 4)
			caption := uint32(rgb(0x0B121F))
			p.Call(hwnd, 35, uintptr(unsafe.Pointer(&caption)), 4)
		}
	}
	n.view.Setup = true
	n.view.Choices = d.choices()
	n.scan()
	n.poll()
	callUser("ShowWindow", hwnd, 5)
	callUser("UpdateWindow", hwnd)
	callUser("SetTimer", hwnd, 1, 1000, 0)
	var message winMessage
	for {
		result, _, e := user32.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(result) == -1 {
			return fmt.Errorf("window message error: %v", e)
		}
		if result == 0 {
			break
		}
		callUser("TranslateMessage", uintptr(unsafe.Pointer(&message)))
		callUser("DispatchMessageW", uintptr(unsafe.Pointer(&message)))
	}
	return nil
}
