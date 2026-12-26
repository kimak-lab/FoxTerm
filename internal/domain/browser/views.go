package browser

// ProjectAccess is a project of this computer, and whether agents in it may use a profile.
type ProjectAccess struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	// Allowed means that agents may use the profile now.
	Allowed bool `json:"allowed"`
	// Changed means that the user has chosen it while it was in another folder. Agents may not use the
	// profile until the user chooses it again.
	Changed bool `json:"changed"`
}

// ProfileAccess is who may use one profile.
type ProfileAccess struct {
	All bool `json:"all"`
	// Projects are all projects of this computer.
	Projects []ProjectAccess `json:"projects"`
}

// AgentAccess is what the settings page shows about agents and profiles.
type AgentAccess struct {
	// Warning says why nothing is allowed, although the user may have allowed something before.
	Warning string `json:"warning"`
	// Profiles has each profile that the user can allow agents to use, by its ID.
	Profiles map[string]ProfileAccess `json:"profiles"`
}

// BrowserUse is a terminal whose agent is using the browser of a profile at this moment.
type BrowserUse struct {
	// Profile is the ID of the profile.
	Profile string `json:"profile"`
	// Terminal is the ID of the terminal.
	Terminal string `json:"terminal"`
}

// AgentTools is what the settings page shows about the tools that agents use a browser with.
type AgentTools struct {
	// Version is the one of chrome-devtools-mcp that this FoxTerm uses.
	Version   string `json:"version"`
	Installed bool   `json:"installed"`
	// Node is the version of Node.js that runs them, or "" with a NodeProblem.
	Node        string `json:"node"`
	NodeProblem string `json:"nodeProblem"`
}

// BannedSites are the sites that agents may not open.
type BannedSites struct {
	Sites []string `json:"sites"`
	// Lost means that the list cannot be read, so agents get no browser until the user starts a new one.
	Lost bool `json:"lost"`
}

// ViewConn is the connection of the panel: a stream of Wails.
type ViewConn interface {
	// Send must be safe to call from several goroutines, and fail once the connection has ended.
	Send([]byte) error
	Receive() ([]byte, error)
	Close() error
}
