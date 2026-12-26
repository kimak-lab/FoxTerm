//go:build linux && cgo && !android && !server

package webguard

/*
#cgo pkg-config: gtk4 webkitgtk-6.0
#include <gtk/gtk.h>
#include <webkit/webkit.h>

extern int foxtermOwnPage(char *address);

// WebKitGTK asks this before it loads a page, also for a link that asks for a new window.
static gboolean decide(WebKitWebView *view, WebKitPolicyDecision *decision, WebKitPolicyDecisionType type, gpointer data) {
	if (type != WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION && type != WEBKIT_POLICY_DECISION_TYPE_NEW_WINDOW_ACTION)
		return FALSE;
	WebKitNavigationAction *action = webkit_navigation_policy_decision_get_navigation_action(WEBKIT_NAVIGATION_POLICY_DECISION(decision));
	const char *address = webkit_uri_request_get_uri(webkit_navigation_action_get_request(action));
	if (address != NULL && foxtermOwnPage((char *)address))
		return FALSE;
	webkit_policy_decision_ignore(decision);
	return TRUE;
}

// guard connects to the web view inside a widget, once. It reports whether there is one.
static int guard(GtkWidget *widget) {
	if (WEBKIT_IS_WEB_VIEW(widget)) {
		if (g_object_get_data(G_OBJECT(widget), "foxterm-guard") == NULL) {
			g_object_set_data(G_OBJECT(widget), "foxterm-guard", widget);
			g_signal_connect(widget, "decide-policy", G_CALLBACK(decide), NULL);
		}
		return 1;
	}
	for (GtkWidget *child = gtk_widget_get_first_child(widget); child != NULL; child = gtk_widget_get_next_sibling(child))
		if (guard(child))
			return 1;
	return 0;
}
*/
import "C"

import (
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func keepOnOwnPages(window *application.WebviewWindow) {
	// The web view exists once it starts to load, and nothing from outside can be in the page before
	// the runtime is ready. Both, in case one of them does not come.
	connect := func(*application.WindowEvent) {
		application.InvokeSync(func() {
			if w := window.NativeWindow(); w == nil || C.guard((*C.GtkWidget)(w)) == 0 {
				log.Print("cannot keep the window on the pages of the app")
			}
		})
	}
	window.OnWindowEvent(events.Linux.WindowLoadStarted, connect)
	window.OnWindowEvent(events.Common.WindowRuntimeReady, connect)
}
