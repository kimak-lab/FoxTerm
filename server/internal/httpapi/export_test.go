package httpapi

import (
	"maps"
	"slices"
	"time"
)

// Patterns are all requests that need somebody who is signed in.
func Patterns() []string { return slices.Sorted(maps.Keys((&server{}).signedIn())) }

func init() { bodyTime = time.Second }
