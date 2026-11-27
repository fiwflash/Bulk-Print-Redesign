// Command register shows a small GUI window to register/unregister the Native
// Messaging host for the Thai national ID card reader. No cmd/console needed:
// the user types the Extension ID into a text box and clicks a button.
//
// It writes the host manifest and a registry key under HKCU (current user),
// so it works WITHOUT administrator rights.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

const hostName = "bulk_card_reader"

// Control IDs
const (
	idEdit      = 1001
	idRegister  = 1002
	idUninstall = 1003
	idStatus    = 1004
)

// Win32 constants
const (
	wsCaption     = 0x00C00000
	wsSysMenu     = 0x00080000
	wsMinimizeBox = 0x00020000
	wsVisible     = 0x10000000
	wsChild       = 0x40000000
	wsTabStop     = 0x00010000
	wsBorder      = 0x00800000
	esAutoHScroll = 0x0080
	bsDefPush     = 0x0001
	ssLeft        = 0x0000

	wmCommand = 0x0111
	wmDestroy = 0x0002
	wmClose   = 0x0010
	wmSetFont = 0x0030

	cwUseDefault = 0x80000000
	swShow       = 5

	idcArrow      = 32512
	idiApp        = 32512
	defaultGuiFont = 17
	colorBtnFace   = 15

	mbIconError = 0x10
	mbIconInfo  = 0x40
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")

	pRegisterClassExW = user32.NewProc("RegisterClassExW")
	pCreateWindowExW  = user32.NewProc("CreateWindowExW")
	pDefWindowProcW   = user32.NewProc("DefWindowProcW")
	pGetMessageW      = user32.NewProc("GetMessageW")
	pTranslateMessage = user32.NewProc("TranslateMessage")
	pDispatchMessageW = user32.NewProc("DispatchMessageW")
	pPostQuitMessage  = user32.NewProc("PostQuitMessage")
	pIsDialogMessageW = user32.NewProc("IsDialogMessageW")
	pSendMessageW     = user32.NewProc("SendMessageW")
	pGetDlgItemTextW  = user32.NewProc("GetDlgItemTextW")
	pSetDlgItemTextW  = user32.NewProc("SetDlgItemTextW")
	pShowWindow       = user32.NewProc("ShowWindow")
	pUpdateWindow     = user32.NewProc("UpdateWindow")
	pLoadCursorW      = user32.NewProc("LoadCursorW")
	pLoadIconW        = user32.NewProc("LoadIconW")
	pGetStockObject   = gdi32.NewProc("GetStockObject")
	pMessageBoxW      = user32.NewProc("MessageBoxW")
	pDestroyWindow    = user32.NewProc("DestroyWindow")
	pGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
)

var (
	hInstance uintptr
	mainHwnd  uintptr
)

type POINT struct {
	X int32
	Y int32
}

type MSG struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
}

type WNDCLASSEXW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

func messageBox(title, text string, flags uintptr) {
	t, _ := syscall.UTF16PtrFromString(text)
	tt, _ := syscall.UTF16PtrFromString(title)
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(tt)), flags)
}

func setStatus(text string) {
	t, _ := syscall.UTF16PtrFromString(text)
	pSetDlgItemTextW.Call(mainHwnd, idStatus, uintptr(unsafe.Pointer(t)))
}

func editText() string {
	buf := make([]uint16, 512)
	n, _, _ := pGetDlgItemTextW.Call(mainHwnd, idEdit, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return strings.TrimSpace(syscall.UTF16ToString(buf[:int(n)]))
}

func applyFont(hwnd uintptr) {
	font, _, _ := pGetStockObject.Call(defaultGuiFont)
	pSendMessageW.Call(hwnd, wmSetFont, font, 1)
}

func createControl(class, text string, style uint32, x, y, w, h int, id uintptr) uintptr {
	cls, _ := syscall.UTF16PtrFromString(class)
	txt, _ := syscall.UTF16PtrFromString(text)
	hwnd, _, _ := pCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(cls)),
		uintptr(unsafe.Pointer(txt)),
		uintptr(style|wsChild|wsVisible),
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		mainHwnd, id, hInstance, 0,
	)
	if hwnd != 0 {
		applyFont(hwnd)
	}
	return hwnd
}

func wndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmCommand:
		switch wParam & 0xFFFF {
		case idRegister:
			id := editText()
			if id == "" {
				messageBox("ลงทะเบียนเครื่องอ่านบัตรประชาชน",
					"กรุณาวาง Extension ID ก่อน\n\n(เปิด chrome://extensions → เปิด Developer mode\nแล้วคัดลอก ID ใต้ชื่อ Printer Redesign)",
					mbIconError)
				return 0
			}
			if err := install(id); err != nil {
				messageBox("ลงทะเบียนเครื่องอ่านบัตรประชาชน", "ลงทะเบียนไม่สำเร็จ:\n"+err.Error(), mbIconError)
				setStatus("ไม่สำเร็จ: " + err.Error())
			} else {
				messageBox("ลงทะเบียนเครื่องอ่านบัตรประชาชน",
					"ลงทะเบียนสำเร็จ!\n\nถัดไป:\n1. ไปที่ chrome://extensions\n2. กดปุ่ม Reload ที่ส่วนขยาย\n3. ในโปรแกรมกดปุ่ม อ่านบัตร เพื่อทดสอบ (เสียบบัตรประชาชน)",
					mbIconInfo)
				setStatus("ลงทะเบียนสำเร็จ — กด Reload ที่ chrome://extensions")
			}
		case idUninstall:
			if err := uninstall(); err != nil {
				messageBox("ลงทะเบียนเครื่องอ่านบัตรประชาชน", "ถอนการลงทะเบียนไม่สำเร็จ:\n"+err.Error(), mbIconError)
			} else {
				messageBox("ลงทะเบียนเครื่องอ่านบัตรประชาชน", "ถอนการลงทะเบียนเรียบร้อยแล้ว", mbIconInfo)
				setStatus("ถอนการลงทะเบียนแล้ว")
			}
		}
		return 0
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0
	case wmClose:
		pDestroyWindow.Call(hwnd)
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
}

func main() {
	hInstance, _, _ = pGetModuleHandleW.Call(0)

	className, _ := syscall.UTF16PtrFromString("BulkCardReaderRegClass")
	title, _ := syscall.UTF16PtrFromString("ลงทะเบียนเครื่องอ่านบัตรประชาชน")

	icon, _, _ := pLoadIconW.Call(0, idiApp)
	cursor, _, _ := pLoadCursorW.Call(0, idcArrow)

	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		LpfnWndProc:   syscall.NewCallback(wndProc),
		HInstance:     hInstance,
		HIcon:         icon,
		HCursor:       cursor,
		HbrBackground: colorBtnFace + 1,
		LpszClassName: className,
		HIconSm:       icon,
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	mainHwnd, _, _ = pCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		uintptr(wsCaption|wsSysMenu|wsMinimizeBox),
		cwUseDefault, cwUseDefault, 500, 330,
		0, 0, hInstance, 0,
	)
	if mainHwnd == 0 {
		messageBox("ลงทะเบียนเครื่องอ่านบัตรประชาชน", "สร้างหน้าต่างไม่สำเร็จ", mbIconError)
		return
	}

	createControl("STATIC",
		"กรอก Extension ID ของส่วนขยาย Printer Redesign\n(เปิด chrome://extensions → Developer mode → คัดลอก ID)",
		ssLeft, 16, 12, 452, 40, 0)
	createControl("STATIC", "Extension ID:", ssLeft, 16, 64, 200, 18, 0)
	createControl("EDIT", "", esAutoHScroll|wsTabStop|wsBorder, 16, 84, 452, 26, idEdit)
	createControl("BUTTON", "ลงทะเบียน", bsDefPush|wsTabStop, 16, 126, 216, 40, idRegister)
	createControl("BUTTON", "ถอนการลงทะเบียน", wsTabStop, 248, 126, 216, 40, idUninstall)
	createControl("STATIC", "วาง Extension ID แล้วกด \"ลงทะเบียน\"", ssLeft, 16, 182, 452, 60, idStatus)

	pShowWindow.Call(mainHwnd, swShow)
	pUpdateWindow.Call(mainHwnd)

	var msg MSG
	for {
		ret, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		if r, _, _ := pIsDialogMessageW.Call(mainHwnd, uintptr(unsafe.Pointer(&msg))); r != 0 {
			continue
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

// ---------------------------------------------------------------------------
// registry install / uninstall (unchanged logic)
// ---------------------------------------------------------------------------

func hostRegistryKeys() []string {
	return []string{
		`Software\Google\Chrome\NativeMessagingHosts\` + hostName,
		`Software\Microsoft\Edge\NativeMessagingHosts\` + hostName,
		`Software\Chromium\NativeMessagingHosts\` + hostName,
	}
}

func install(extID string) error {
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(exePath)

	readerExe := filepath.Join(dir, hostName+".exe")
	if _, err := os.Stat(readerExe); err != nil {
		return fmt.Errorf("ไม่พบไฟล์ %s.exe ในโฟลเดอร์เดียวกับ register.exe\n(%s)", hostName, dir)
	}

	manifest := map[string]interface{}{
		"name":        hostName,
		"description": "อ่านบัตรประชาชนไทย (ชื่อ-นามสกุล + ที่อยู่) สำหรับพิมพ์จ่าหน้า",
		"path":        readerExe,
		"type":        "stdio",
		"allowed_origins": []string{
			"chrome-extension://" + extID + "/",
		},
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}

	manifestPath := filepath.Join(dir, hostName+".json")
	if err := os.WriteFile(manifestPath, data, 0o644); err != nil {
		return fmt.Errorf("เขียนไฟล์ %s ไม่ได้: %v", manifestPath, err)
	}

	for _, k := range hostRegistryKeys() {
		key, _, err := registry.CreateKey(registry.CURRENT_USER, k, registry.SET_VALUE)
		if err != nil {
			return fmt.Errorf("สร้าง registry key ไม่ได้ (%s): %v", k, err)
		}
		if err := key.SetStringValue("", manifestPath); err != nil {
			key.Close()
			return fmt.Errorf("เขียน registry ไม่ได้ (%s): %v", k, err)
		}
		key.Close()
	}
	return nil
}

func uninstall() error {
	for _, k := range hostRegistryKeys() {
		_ = registry.DeleteKey(registry.CURRENT_USER, k)
	}
	return nil
}
