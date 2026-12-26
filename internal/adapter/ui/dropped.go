package ui

import (
	"runtime"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/domain/session"
)

// droppedOn is the attribute that says which terminal an element of the page shows. The page marks the element
// with data-file-drop-target too, so that Wails tells about files that are dropped on it, and on nothing else.
const droppedOn = "data-terminal"

// FilesDropped is the data of the "files-dropped" event: what the page has to paste into a terminal, each text on
// its own, or why it may not.
type FilesDropped struct {
	Terminal string   `json:"terminal"`
	Texts    []string `json:"texts"`
	Error    string   `json:"error"`
}

// filesDropped tells the page about files that the user has dropped on a terminal.
func (a *App) filesDropped(e *application.WindowEvent) {
	target := e.Context().DropTargetDetails()
	if target == nil {
		return
	}
	a.app.Event.Emit("files-dropped", dropped(target.Attributes[droppedOn], e.Context().DroppedFiles(), a.parts.Manager.Projects()))
}

func dropped(terminal string, paths []string, projects []session.Project) FilesDropped {
	refused := func(why string) FilesDropped { return FilesDropped{Terminal: terminal, Error: why} }
	if strings.Contains(terminal, ":") {
		return refused("This terminal is on another computer, which does not have the files. Copy them there first.")
	}
	for _, p := range projects {
		for _, t := range p.Terminals {
			if t.ID != terminal {
				continue
			}
			if err := session.CheckDrop(t.Status); err != nil {
				return refused(err.Error())
			}
			texts, err := session.PathsToPaste(t.Kind, runtime.GOOS == "windows", paths)
			if err != nil {
				return refused(err.Error())
			}
			return FilesDropped{Terminal: terminal, Texts: texts}
		}
	}
	return refused("This terminal is not there anymore.")
}
