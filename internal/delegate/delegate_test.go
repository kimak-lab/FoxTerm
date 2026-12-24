package delegate

import "testing"

func TestAddress(t *testing.T) {
	for _, name := range []string{"desktop:shop/api", "my-pc:a/b"} {
		if a, err := ParseAddress(name); err != nil || a.String() != name {
			t.Errorf("%q: %+v %v", name, a, err)
		}
	}
	for _, name := range []string{"", "shop/api", "desktop:shop", "desktop:/api", ":shop/api", "desktop:shop/", "desktop:shop/api/x", "a:b:c/d", "a:b/c:d"} {
		if a, err := ParseAddress(name); err == nil {
			t.Errorf("%q: %+v", name, a)
		}
	}
}
