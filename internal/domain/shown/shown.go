// Package shown is all that an agent knows about organizations: their names, and whose projects the window shows.
package shown

// Organization has no ID and no address, with which somebody could do more than choose it.
type Organization struct {
	Name  string `json:"name"`
	Shown bool   `json:"shown"`
}

// Window is what an agent can do with them.
type Window interface {
	Organizations() ([]Organization, error)
	// ShowOrganization makes the window show the one with this name.
	ShowOrganization(name string) (Organization, error)
	// OrganizationOf returns the name of the one that a project of this computer belongs to, as Organizations gives it,
	// or "" if there are not several.
	OrganizationOf(projectID string) string
}
