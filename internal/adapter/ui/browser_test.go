package ui

import (
	"reflect"
	"slices"
	"testing"

	localbrowser "foxterm/internal/infra/browser"
)

func TestOpenInDefault(t *testing.T) {
	var opened []string
	s := &BrowserService{openDefault: func(address string) error {
		opened = append(opened, address)
		return nil
	}}
	for _, address := range []string{"", "file:///etc/passwd", "javascript:alert(1)", "data:text/html,x", "chrome://settings", "--headless", "example.com"} {
		if err := s.OpenInDefault(address); err == nil {
			t.Errorf("%q was opened in the default browser", address)
		}
	}
	if len(opened) != 0 {
		t.Errorf("%q", opened)
	}
	if err := s.OpenInDefault(" localhost:5173 "); err != nil || len(opened) != 1 || opened[0] != "http://localhost:5173" {
		t.Errorf("%q %v", opened, err)
	}
}

// The methods of the service are what the page can call, so none may hand out what gives a browser to
// an agent.
func TestBrowserServiceHandsOutNoGrant(t *testing.T) {
	secret := []reflect.Type{
		reflect.TypeFor[localbrowser.Grant](), reflect.TypeFor[localbrowser.Grants](),
		reflect.TypeFor[localbrowser.Bridge](), reflect.TypeFor[localbrowser.Session](),
	}
	seen := map[reflect.Type]bool{}
	var check func(method string, of reflect.Type)
	check = func(method string, of reflect.Type) {
		if slices.Contains(secret, of) {
			t.Errorf("%s hands out %s", method, of)
		}
		if seen[of] {
			return
		}
		seen[of] = true
		switch of.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map, reflect.Chan:
			check(method, of.Elem())
		case reflect.Struct:
			for i := range of.NumField() {
				if f := of.Field(i); f.IsExported() {
					check(method, f.Type)
				}
			}
		}
	}
	service := reflect.TypeFor[*BrowserService]()
	for i := range service.NumMethod() {
		method := service.Method(i)
		for j := range method.Type.NumOut() {
			check(method.Name, method.Type.Out(j))
		}
	}
}
