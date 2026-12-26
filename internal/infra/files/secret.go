package files

import (
	"foxterm/internal/domain/files"
)

import "strings"

// coveredAsOpened reports whether an open file has to be covered, judging by what the system says
// that it and the folder of the project are really called. That is for Windows, where one file has
// more than one name, and links are followed when it is opened. It is covered if the system does not
// tell, or if it is not the file that was checked.
func coveredAsOpened(folder, file string, err error, resolved string) bool {
	return err != nil || !strings.EqualFold(file, strings.TrimSuffix(folder, "/")+"/"+resolved) || files.IsSecret(file)
}
