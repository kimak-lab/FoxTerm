//go:build !server

package ui

/*
#cgo pkg-config: gtk4 webkitgtk-6.0
#include <gtk/gtk.h>
#include <webkit/webkit.h>

// The target is the page itself if the button goes up outside of it.
#define MOUSE_EVENT \
	"(document.elementFromPoint(%d, %d) ?? document.documentElement).dispatchEvent(new MouseEvent('%s', {" \
	"bubbles: true, cancelable: true, composed: true, view: window, detail: 1, clientX: %d, clientY: %d, " \
	"button: %d, buttons: %d, ctrlKey: %s, shiftKey: %s, altKey: %s, metaKey: %s}))"

#define HAS(mask) ((state & (mask)) ? "true" : "false")

static gboolean on_side_button(GtkEventControllerLegacy *controller, GdkEvent *event, gpointer data) {
	GdkEventType type = gdk_event_get_event_type(event);
	if (type != GDK_BUTTON_PRESS && type != GDK_BUTTON_RELEASE)
		return FALSE;
	guint native = gdk_button_event_get_button(event);
	if (native != 8 && native != 9)
		return FALSE;

	GtkWidget *view = gtk_event_controller_get_widget(GTK_EVENT_CONTROLLER(controller));
	GtkNative *window = gtk_widget_get_native(view);
	double x, y, left, top;
	graphene_point_t at;
	if (window == NULL || !gdk_event_get_position(event, &x, &y))
		return TRUE;
	// The place is that on the surface, which has the shadow of the window too.
	gtk_native_get_surface_transform(window, &left, &top);
	if (!gtk_widget_compute_point(GTK_WIDGET(window), view, &GRAPHENE_POINT_INIT(x - left, y - top), &at))
		return TRUE;
	double zoom = webkit_web_view_get_zoom_level(WEBKIT_WEB_VIEW(view));
	// Whole numbers, because others are written with the comma of some languages.
	int px = at.x / zoom, py = at.y / zoom;

	gboolean down = type == GDK_BUTTON_PRESS;
	GdkModifierType state = gdk_event_get_modifier_state(event);
	int button = native == 8 ? 3 : 4;
	int buttons = (state & GDK_BUTTON1_MASK ? 1 : 0) | (state & GDK_BUTTON3_MASK ? 2 : 0) | (state & GDK_BUTTON2_MASK ? 4 : 0) |
		(down ? 1 << button : 0);
	char *script = g_strdup_printf(MOUSE_EVENT, px, py, down ? "mousedown" : "mouseup", px, py, button, buttons,
		HAS(GDK_CONTROL_MASK), HAS(GDK_SHIFT_MASK), HAS(GDK_ALT_MASK), HAS(GDK_SUPER_MASK));
	webkit_web_view_evaluate_javascript(WEBKIT_WEB_VIEW(view), script, -1, NULL, NULL, NULL, NULL, NULL);
	g_free(script);
	return TRUE;
}

// watch_side_buttons connects to the web view inside a widget, once.
static gboolean watch_side_buttons(GtkWidget *widget) {
	if (WEBKIT_IS_WEB_VIEW(widget)) {
		if (g_object_get_data(G_OBJECT(widget), "foxterm-side-buttons") == NULL) {
			g_object_set_data(G_OBJECT(widget), "foxterm-side-buttons", widget);
			GtkEventController *controller = gtk_event_controller_legacy_new();
			// Before the web view itself.
			gtk_event_controller_set_propagation_phase(controller, GTK_PHASE_CAPTURE);
			g_signal_connect(controller, "event", G_CALLBACK(on_side_button), NULL);
			gtk_widget_add_controller(widget, controller);
		}
		return TRUE;
	}
	for (GtkWidget *child = gtk_widget_get_first_child(widget); child != NULL; child = gtk_widget_get_next_sibling(child))
		if (watch_side_buttons(child))
			return TRUE;
	return FALSE;
}
*/
import "C"

import (
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// fixSideButtons gives the page the back and forward buttons of the mouse, with the numbers that every other
// browser has for them.
//
// WebKitGTK only knows three buttons, and tells the page that any other one is the left button. So going back on
// the screen of another computer, or in the browser panel, would click there instead.
func fixSideButtons(window *application.WebviewWindow) {
	window.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		application.InvokeSync(func() {
			if w := window.NativeWindow(); w == nil || C.watch_side_buttons((*C.GtkWidget)(w)) == 0 {
				log.Print("the back and forward buttons of the mouse do not work in this window")
			}
		})
	})
}
