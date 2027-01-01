//go:build windows

package driver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Windows 11 Notepad needs about 45 ms for each edit in a long line, and it
// mixes up and loses synthesized keystrokes that arrive faster. Its editor
// accepts the standard "replace the selection" message, which waits for the
// editor and costs the same for one letter or twenty. Text goes in that way, in
// small pieces so Stop still ends it. Every other app gets keystrokes.

var (
	procGetGUIThreadInfo = focusUser32.NewProc("GetGUIThreadInfo")
	procGetClassNameW    = focusUser32.NewProc("GetClassNameW")
	procSendMsgTimeoutW  = focusUser32.NewProc("SendMessageTimeoutW")
)

const (
	notepadEditorClass = "RichEditD2DPT"
	emReplaceSel       = 0x00C2
	smtoAbortIfHung    = 0x0002

	notepadPiece = 20 // characters per edit
	notepadPause = 5 * time.Millisecond
	keyTypePause = 15 * time.Millisecond
)

var errNotepadBusy = errors.New("Notepad did not accept the text")

// guiThreadInfo is the Win32 GUITHREADINFO structure.
type guiThreadInfo struct {
	Size                                           uint32
	Flags                                          uint32
	Active, Focus, Capture, Menu, MoveSize, HCaret uintptr
	CaretRect                                      winRect
}

func windowClass(hwnd uintptr) string {
	buf := make([]uint16, 128)
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

// focusedNotepadEditor returns the Notepad editor that has the keyboard focus,
// or 0 when the focus is anywhere else, such as Notepad's search box.
func focusedNotepadEditor() uintptr {
	info := guiThreadInfo{}
	info.Size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := procGetGUIThreadInfo.Call(0, uintptr(unsafe.Pointer(&info))); ok == 0 || info.Focus == 0 {
		return 0
	}
	if windowClass(info.Focus) != notepadEditorClass {
		return 0
	}
	return info.Focus
}

// insertText puts text at the caret of an editor, as an undoable edit.
func insertText(editor uintptr, units []uint16) bool {
	text := append(append([]uint16(nil), units...), 0)
	var res uintptr
	ok, _, _ := procSendMsgTimeoutW.Call(editor, emReplaceSel, 1, uintptr(unsafe.Pointer(&text[0])),
		smtoAbortIfHung, 2000, uintptr(unsafe.Pointer(&res)))
	return ok != 0
}

// sendUnicodeKeys types text as synthesized Unicode keystrokes.
func sendUnicodeKeys(units []uint16) {
	in := make([]winKbdInput, 0, 2*len(units))
	for _, u := range units {
		in = append(in,
			winKbdInput{Type: inputKeyboard, Ki: keybdInput{WScan: u, DwFlags: keyEventUnicode}},
			winKbdInput{Type: inputKeyboard, Ki: keybdInput{WScan: u, DwFlags: keyEventUnicode | keyEventKeyUp}})
	}
	procSendInput.Call(uintptr(len(in)), uintptr(unsafe.Pointer(&in[0])), unsafe.Sizeof(in[0]))
	noteOwnInput()
}

// TypeText types any UTF-8 text into the focused app. It stops when ctx is
// cancelled, so Stop also ends text that is already being typed.
func (w *WindowsDriver) TypeText(ctx context.Context, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !w.share.on.Load() {
		_, err := w.typeHere(ctx, text, func() bool { return false })
		return err
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	// The person may start typing in the middle of a long text, or a window may
	// come to the front by itself. Nothing more is sent then, and the rest
	// follows in the next pause.
	breaks := 0
	for rest := []rune(text); len(rest) > 0; {
		sent := 0
		err := w.withFocus(ctx, func() (err error) {
			sent, err = w.typeHere(ctx, string(rest), func() bool {
				own, _ := w.ownWindow()
				return userElsewhere(own) || !w.holdsKeys() && userKeyDown()
			})
			return err
		})
		if !errors.Is(err, errInterrupted) {
			return err
		}
		rest = rest[sent:]
		if breaks++; breaks > 20 {
			return fmt.Errorf("%w. Still missing at the end: %q", ErrUserBusy, string(rest))
		}
		if own, _ := w.ownWindow(); own != 0 {
			w.giveBack(own)
		}
	}
	return nil
}

func (w *WindowsDriver) holdsKeys() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return len(w.heldKeys) > 0
}

var errInterrupted = errors.New("the user started typing")

// typeHere types into the window in front and returns how many characters went
// out. yield is asked before every piece, and ends the typing with
// errInterrupted when it returns true.
func (w *WindowsDriver) typeHere(ctx context.Context, text string, yield func() bool) (sent int, err error) {
	ensureForeignFocus()
	if editor := focusedNotepadEditor(); editor != 0 {
		// Keep a Windows line break from being split into two.
		text = strings.ReplaceAll(text, "\r\n", "\n")
		err = typeText(ctx, text, notepadPiece, notepadPause, func(units []uint16) error {
			if yield() {
				return errInterrupted
			}
			if !insertText(editor, units) {
				return errNotepadBusy
			}
			sent += len(utf16.Decode(units))
			return nil
		})
		return sent, err
	}
	err = typeText(ctx, text, 1, keyTypePause, func(units []uint16) error {
		if yield() {
			return errInterrupted
		}
		sendUnicodeKeys(units)
		sent++
		return nil
	})
	return sent, err
}
