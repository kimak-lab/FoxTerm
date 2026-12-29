package sessions

import "slices"

// While FoxTerm is locked, programs keep running, but nobody sees or changes anything. Every method of Manager that lets
// somebody do so asks Locked first, whether it is for the window, for an agent, or for another computer. TestLocked knows
// which ones do not, and why.

// Locked is the one of Config.
func (m *Manager) Locked() error {
	if m.cfg.Locked == nil {
		return nil
	}
	return m.cfg.Locked()
}

// CloseViewers ends the output to everybody who watches a terminal. Call it when Locked returns an error from now on.
func (m *Manager) CloseViewers() {
	m.mu.Lock()
	var terms []*terminal
	for _, s := range m.sessions {
		if s.term != nil {
			terms = append(terms, s.term)
		}
	}
	m.mu.Unlock()
	for _, t := range terms {
		t.mu.Lock()
		viewers := slices.Clone(t.viewers)
		t.mu.Unlock()
		for _, v := range viewers {
			v.Close()
		}
	}
}
