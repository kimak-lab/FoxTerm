package lsp

import (
	"bytes"
	"os"
	"strconv"
)

// groupMemory returns how much memory the processes of a group have in RAM, so of a server and of
// what it runs. Memory that they share is counted more than once.
func groupMemory(group int) (total int64) {
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// After the name in parentheses: state, parent, group, and as the 22nd field the pages.
		fields := bytes.Fields(stat[bytes.LastIndexByte(stat, ')')+1:])
		if len(fields) < 22 || string(fields[2]) != strconv.Itoa(group) {
			continue
		}
		pages, _ := strconv.ParseInt(string(fields[21]), 10, 64)
		total += pages * int64(os.Getpagesize())
	}
	return total
}
