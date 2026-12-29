package relay

import "time"

func init() { checkEvery, blind, joinTime = 100*time.Millisecond, time.Second, 2*time.Second }

// Open is what the relay does with a ticket.
func (s Secret) Open(text string, now time.Time) (Pair, error) { return s.open(text, now) }
