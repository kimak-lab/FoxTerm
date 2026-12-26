package settings

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"foxterm/internal/domain/settings"
)

// monoRE finds monospace fonts that do not declare themselves as such, for example Noto Sans Mono.
var monoRE = regexp.MustCompile(`(?i)mono|code|consol|courier`)

// Fonts lists the installed monospace fonts that have Latin letters.
func Fonts(ctx context.Context) ([]string, error) {
	list, err := installedFonts(ctx)
	if err != nil {
		return nil, fmt.Errorf("Cannot list the installed fonts: %w", err)
	}
	return parseFonts(list), nil
}

// parseFonts reads one font per line: its fontconfig spacing, "|", and its name.
func parseFonts(list string) []string {
	const dual = 90 // the lowest fontconfig spacing with a fixed width
	fonts := []string{}
	for line := range strings.Lines(list) {
		spacing, name, _ := strings.Cut(strings.TrimSpace(line), "|")
		n, _ := strconv.Atoi(spacing)
		if (n >= dual || monoRE.MatchString(name)) && settings.ValidFont(name) {
			fonts = append(fonts, name)
		}
	}
	slices.SortFunc(fonts, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return slices.Compact(fonts)
}
