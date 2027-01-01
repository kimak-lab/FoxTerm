package mcpserver

import (
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"foxterm/internal/domain/agenttools"
)

// Server is an MCP server that offers the tools that the user has turned on. A client is told when they change. That only
// spares an agent from calling one in vain: the app is what refuses it.
type Server struct {
	*mcp.Server

	mu sync.Mutex
	on func(agenttools.Name) bool
	// tools has what adds each one to the server, also the ones that are off, and offered the ones that are there.
	tools   map[agenttools.Name]func()
	offered map[agenttools.Name]bool
}

func newServer(version, instructions string, on func(agenttools.Name) bool) *Server {
	if on == nil {
		on = agenttools.Choices(nil).On
	}
	return &Server{
		// Also if all of them are off now.
		Server: mcp.NewServer(&mcp.Implementation{Name: "foxterm", Version: version}, &mcp.ServerOptions{Instructions: instructions, HasTools: true}),
		on:     on, tools: map[agenttools.Name]func(){}, offered: map[agenttools.Name]bool{},
	}
}

func (s *Server) register(name agenttools.Name, add func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tools[name] = add
	s.offerLocked(name)
}

func (s *Server) offerLocked(name agenttools.Name) {
	// The ones that are not in the settings, for messages, are always there.
	switch on := s.on(name) || !name.Known(); {
	case on == s.offered[name]:
	case on:
		s.tools[name]()
		s.offered[name] = true
	default:
		s.RemoveTools(string(name))
		s.offered[name] = false
	}
}

// SetTools changes which tools the user has turned on.
func (s *Server) SetTools(on func(agenttools.Name) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.on = on
	for name := range s.tools {
		s.offerLocked(name)
	}
}
