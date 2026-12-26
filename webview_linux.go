//go:build !server

package main

/*
#cgo pkg-config: gtk4
#include <gtk/gtk.h>

static void disable_key_menu(GtkWidget *widget) {
	if (GTK_IS_TEXT_VIEW(widget)) {
		gtk_widget_action_set_enabled(widget, "menu.popup", FALSE);
		return;
	}
	for (GtkWidget *c = gtk_widget_get_first_child(widget); c != NULL; c = gtk_widget_get_next_sibling(c))
		disable_key_menu(c);
}
*/
import "C"

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// disableKeyMenu stops Shift+F10 and the Menu key from opening a useless menu on top of the page.
//
// WebKitGTK sends every key to a hidden text view inside the web view too, to find out which editing
// command it stands for. For these keys, that text view opens its own menu, which acts on the hidden
// text, and the page cannot prevent it. Only this menu is turned off: the page still gets the keys,
// and right-clicking still opens the menu of the web view.
func disableKeyMenu(window *application.WebviewWindow) {
	window.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		application.InvokeSync(func() {
			if w := window.NativeWindow(); w != nil {
				C.disable_key_menu((*C.GtkWidget)(w))
			}
		})
	})
}
