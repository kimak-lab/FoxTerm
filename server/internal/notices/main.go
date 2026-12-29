// Command notices writes the licenses of all modules in the server, for the image.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

type pkg struct {
	Standard bool
	Module   *struct {
		Path, Version, Dir string
		Main               bool
		Replace            *struct{ Path string }
	}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	cmd := exec.Command("go", "list", "-deps", "-json=Standard,Module", "./cmd/foxterm-server")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return err
	}
	dirs := map[string]string{}
	for d := json.NewDecoder(strings.NewReader(string(out))); ; {
		var p pkg
		if err := d.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return err
		}
		if m := p.Module; !p.Standard && m != nil && !m.Main && m.Replace == nil {
			dirs[m.Path+" "+m.Version] = m.Dir
		}
	}
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return err
	}
	dirs["The Go standard library"] = strings.TrimSpace(string(root))
	names := make([]string, 0, len(dirs))
	for n := range dirs {
		names = append(names, n)
	}
	slices.Sort(names)
	fmt.Println("FoxTerm Server includes the software below, which stays under its own license.")
	for _, n := range names {
		var files []string
		for _, pattern := range []string{"LICENSE*", "LICENCE*", "COPYING*", "NOTICE*", "PATENTS"} {
			found, _ := filepath.Glob(filepath.Join(dirs[n], pattern))
			files = append(files, found...)
		}
		if len(files) == 0 {
			return fmt.Errorf("%s has no license", n)
		}
		for _, f := range files {
			body, err := os.ReadFile(f)
			if err != nil {
				return err
			}
			fmt.Printf("\n%s\n%s: %s\n\n%s\n", strings.Repeat("=", 80), n, filepath.Base(f), body)
		}
	}
	return nil
}
