package settings

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// monoRE finds monospace fonts that do not declare themselves as such, for example Noto Sans Mono.
var monoRE = regexp.MustCompile(`(?i)mono|code|consol|courier`)

// Fonts lists the installed monospace fonts that have Latin letters.
func Fonts(ctx context.Context) ([]string, error) {
	out, err := exec.CommandContext(ctx, "fc-list", "--format", `%{spacing}|%{family[0]}\n`, ":lang=en").Output()
	if err != nil {
		return nil, fmt.Errorf("Cannot list the installed fonts: %w", err)
	}
	return parseFonts(string(out)), nil
}

func parseFonts(list string) []string {
	const dual = 90 // the lowest fontconfig spacing with a fixed width
	fonts := []string{}
	for line := range strings.Lines(list) {
		spacing, name, _ := strings.Cut(strings.TrimSpace(line), "|")
		n, _ := strconv.Atoi(spacing)
		if (n >= dual || monoRE.MatchString(name)) && fontRE.MatchString(name) {
			fonts = append(fonts, name)
		}
	}
	slices.SortFunc(fonts, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return slices.Compact(fonts)
}
