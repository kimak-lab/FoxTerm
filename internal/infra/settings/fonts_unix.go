//go:build !windows && !darwin

package settings

import (
	"context"
	"os/exec"
)

func installedFonts(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "fc-list", "--format", `%{spacing}|%{family[0]}\n`, ":lang=en").Output()
	return string(out), err
}
