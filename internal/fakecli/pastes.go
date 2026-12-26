//go:build !windows

package fakecli

import "bufio"

// readPastes prepares the terminal for pasted lines. Its line editor passes them on as they are.
func readPastes(*bufio.Scanner) {}
