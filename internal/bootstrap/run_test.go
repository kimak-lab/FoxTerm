package bootstrap

import "testing"

func TestToastStart(t *testing.T) {
	for _, c := range []struct {
		goos string
		args []string
		want bool
	}{
		{"windows", []string{"%1", "-Embedding"}, true},
		{"windows", []string{"-Embedding"}, true},
		{"windows", []string{"whatever it was", "-Embedding"}, true},
		{"windows", nil, false},
		{"windows", []string{"%1"}, false},
		{"windows", []string{"-Embedding", "mcp"}, false},
		{"windows", []string{"-embedding-"}, false},
		{"linux", []string{"-Embedding"}, false},
	} {
		if got := toastStart(c.goos, c.args); got != c.want {
			t.Errorf("toastStart(%q, %q) = %v", c.goos, c.args, got)
		}
	}
}
