package ui

import (
	"foxterm/internal/domain/checks"
	usecase "foxterm/internal/usecase/checks"
)

// CheckService runs the checks of the projects of this computer. It is only for the window: a check runs a program with all
// rights of the user, so nothing that agents or other computers reach may call it.
type CheckService struct{ checks *usecase.Service }

// Overview returns the checks that are set, and their last results. The page gets it again with each "checks" event.
func (s *CheckService) Overview() checks.Overview { return s.checks.Overview() }

// Save sets the check of a project, or removes it if the command is empty.
func (s *CheckService) Save(projectID string, c checks.Settings) error {
	return s.checks.Save(projectID, c)
}

// Run starts the check in the folder of a session, and Cancel ends it.
func (s *CheckService) Run(terminal string) error    { return s.checks.Run(terminal) }
func (s *CheckService) Cancel(terminal string) error { return s.checks.Cancel(terminal) }

// Output returns what the last check in the folder of a session has written so far.
func (s *CheckService) Output(terminal string) (checks.Output, error) {
	return s.checks.Output(terminal)
}
