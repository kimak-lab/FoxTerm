// Package shown is what an agent can do with the app window: make it show a session, and know the names of organizations and
// whose projects it shows.
package shown

// Organization has no ID and no address, with which somebody could do more than choose it.
type Organization struct {
	Name  string `json:"name"`
	Shown bool   `json:"shown"`
}

// Window is that.
type Window interface {
	// ShowTerminal asks the window to show a terminal of this computer, over the others with maximize. The window does not come
	// to the front, moves no typing there, and asks the user first if they are busy, so it does not say what has happened.
	ShowTerminal(projectID, name string, maximize bool)
	Organizations() ([]Organization, error)
	// FindOrganization returns the one with this name, or an error that lists them.
	FindOrganization(name string) (Organization, error)
	// ShowOrganization makes the window show the one with this name.
	ShowOrganization(name string) (Organization, error)
	// OrganizationOf returns the name of the one that a project of this computer belongs to, as Organizations gives it,
	// or "" if there are not several.
	OrganizationOf(projectID string) string
	// PlaceProject lets a project that was just created belong to the organization with this name. It moves no other one.
	PlaceProject(projectID, organization string) error
}
