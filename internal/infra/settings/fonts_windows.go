package settings

import (
	"context"
	"errors"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// logFont is LOGFONTW. As the first field of ENUMLOGFONTEXW, it can also be read from that.
type logFont struct {
	height, width, escapement, orientation, weight int32
	italic, underline, strikeOut, charSet          byte
	outPrecision, clipPrecision, quality, pitch    byte
	faceName                                       [32]uint16
}

var (
	user32              = windows.NewLazySystemDLL("user32.dll")
	gdi32               = windows.NewLazySystemDLL("gdi32.dll")
	getDC               = user32.NewProc("GetDC")
	releaseDC           = user32.NewProc("ReleaseDC")
	enumFontFamiliesExW = gdi32.NewProc("EnumFontFamiliesExW")

	// fontLines is what addFont has found. A callback can never be freed, so there is only one.
	fontsMu   sync.Mutex
	fontLines strings.Builder
	addFont   = sync.OnceValue(func() uintptr {
		return windows.NewCallback(func(font *logFont, _, _, _ uintptr) uintptr {
			const pitchMask, fixedPitch = 3, 1
			spacing := "0|"
			if font.pitch&pitchMask == fixedPitch {
				spacing = "100|"
			}
			// Names with "@" are for vertical text. parseFonts leaves them out.
			fontLines.WriteString(spacing + windows.UTF16ToString(font.faceName[:]) + "\n")
			return 1 // continue
		})
	})
)

func installedFonts(context.Context) (string, error) {
	fontsMu.Lock()
	defer fontsMu.Unlock()
	fontLines.Reset()
	screen, _, _ := getDC.Call(0)
	if screen == 0 {
		return "", errors.New("the screen is not available")
	}
	defer releaseDC.Call(0, screen)
	// The zero value asks for every font with the ANSI character set, which has the Latin letters.
	var all logFont
	_, _, _ = enumFontFamiliesExW.Call(screen, uintptr(unsafe.Pointer(&all)), addFont(), 0, 0)
	return fontLines.String(), nil
}
