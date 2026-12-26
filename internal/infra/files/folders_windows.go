package files

import "golang.org/x/sys/windows"

func listDrives() []string {
	out := []string{}
	mask, _ := windows.GetLogicalDrives()
	for i := range 26 {
		if mask&(1<<i) != 0 {
			out = append(out, string(rune('A'+i))+`:\`)
		}
	}
	return out
}
