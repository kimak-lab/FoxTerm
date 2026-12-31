//go:build !server

// Package syskeys asks the desktop for the keys that it usually takes itself, such as Super and Alt+Tab, for one
// window at a time.
package syskeys

/*
#cgo pkg-config: gtk4
#include <gtk/gtk.h>

// This is in calls_linux.go.
extern void foxtermKeysChanged(guintptr keys, int got);

static void on_keys(GdkToplevel *top, GParamSpec *spec, gpointer keys) {
	gboolean got = FALSE;
	g_object_get(top, "shortcuts-inhibited", &got, NULL);
	foxtermKeysChanged((guintptr)keys, got);
}

// keys_take asks for the keys, and returns what they were asked for with a reference, or NULL.
static GdkToplevel *keys_take(void *window, guintptr keys, gulong *handler) {
	GdkSurface *s = gtk_native_get_surface(GTK_NATIVE(window));
	if (s == NULL || !GDK_IS_TOPLEVEL(s))
		return NULL;
	GdkToplevel *top = g_object_ref(GDK_TOPLEVEL(s));
	*handler = g_signal_connect(top, "notify::shortcuts-inhibited", G_CALLBACK(on_keys), (gpointer)keys);
	gdk_toplevel_inhibit_system_shortcuts(top, NULL);
	return top;
}

static void keys_give_back(GdkToplevel *top, gulong handler) {
	// First, because this is no news.
	g_signal_handler_disconnect(top, handler);
	if (!gdk_surface_is_destroyed(GDK_SURFACE(top)))
		gdk_toplevel_restore_system_shortcuts(top);
	g_object_unref(top);
}
*/
import "C"

import (
	"runtime/cgo"
	"unsafe"
)

// Keys are the keys for one window. Its fields belong to the main thread.
type Keys struct {
	run    func(func())
	window func() unsafe.Pointer

	top     *C.GdkToplevel // nil unless they are asked for
	handler C.gulong
	self    cgo.Handle
	changed func(got bool)
}

// New returns the keys for a window of GTK. window returns nil once that is closed, and is only called on the main
// thread. run has to run a function there, without waiting for it.
func New(run func(func()), window func() unsafe.Pointer) *Keys {
	return &Keys{run: run, window: window}
}

// Take asks for the keys, or gives them back. The desktop may ask the user first, and it can take the keys back:
// changed is told each time. It is told nothing if the user refuses, because the desktop does not say so.
//
// They only come while the window has the keyboard. Asking has to go on while it has not: the desktop asks the
// user in a window of its own.
func (k *Keys) Take(take bool, changed func(got bool)) {
	k.run(func() {
		if k.top != nil {
			C.keys_give_back(k.top, k.handler)
			k.self.Delete()
			k.top, k.changed = nil, nil
		}
		if !take {
			return
		}
		if w := k.window(); w != nil {
			k.self, k.changed = cgo.NewHandle(k), changed
			if k.top = C.keys_take(w, C.guintptr(k.self), &k.handler); k.top != nil {
				return
			}
			k.self.Delete()
			k.changed = nil
		}
		changed(false)
	})
}
