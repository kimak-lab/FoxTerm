package fakecli

import (
	"bufio"
	"bytes"
	"os"

	"golang.org/x/sys/windows"
)

// readPastes reads the console as the real CLIs do, every key as it is typed, because its line editor
// loses the line breaks of pasted text. Enter is a carriage return then.
func readPastes(in *bufio.Scanner) {
	console := windows.Handle(os.Stdin.Fd())
	var mode uint32
	err := windows.GetConsoleMode(console, &mode)
	if err == nil {
		mode &^= windows.ENABLE_LINE_INPUT | windows.ENABLE_ECHO_INPUT | windows.ENABLE_PROCESSED_INPUT
		err = windows.SetConsoleMode(console, mode|windows.ENABLE_VIRTUAL_TERMINAL_INPUT)
	}
	if err != nil {
		panic(err)
	}
	in.Split(func(data []byte, _ bool) (int, []byte, error) {
		if i := bytes.IndexByte(data, '\r'); i >= 0 {
			return i + 1, data[:i], nil
		}
		return 0, nil, nil
	})
}
