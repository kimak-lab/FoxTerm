package webguard

import (
	"errors"
	"reflect"
)

// embeddedPolicy is what the wrapper of Wails around a WebView2 offers. EmbeddedPolicy lets the window
// go only where allow says, opens no new windows, and downloads nothing.
type embeddedPolicy interface {
	EmbeddedPolicy(allow func(string) bool) (func(), error)
}

// webView2Of returns the wrapper around the WebView2 of a window of Wails, or nil while it has no
// WebView2. Wails cannot cancel a navigation of a window on Windows, but the wrapper can, and Wails
// keeps it in unexported fields. A test checks what this relies on against the source of the version of
// Wails in use.
func webView2Of(window any) (embeddedPolicy, error) {
	field := func(of reflect.Value, name string) reflect.Value {
		for of.Kind() == reflect.Pointer || of.Kind() == reflect.Interface {
			of = of.Elem()
		}
		if of.Kind() != reflect.Struct {
			return reflect.Value{}
		}
		return of.FieldByName(name)
	}
	wrapper := field(field(reflect.ValueOf(window), "impl"), "chromium")
	webview := field(wrapper, "webview")
	if wrapper.Kind() != reflect.Pointer || webview.Kind() != reflect.Pointer {
		return nil, errors.New("this version of Wails keeps the WebView2 of a window elsewhere")
	}
	view, ok := reflect.NewAt(wrapper.Type().Elem(), wrapper.UnsafePointer()).Interface().(embeddedPolicy)
	if !ok {
		return nil, errors.New("this version of Wails has no rules for a WebView2")
	}
	if webview.IsNil() {
		return nil, nil
	}
	return view, nil
}
