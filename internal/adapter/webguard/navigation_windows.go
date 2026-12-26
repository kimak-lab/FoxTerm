//go:build !server

package webguard

import (
	"log"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// keepOnOwnPages also stops new windows and downloads: the app needs neither, and Wails has one call
// for all three.
func keepOnOwnPages(window *application.WebviewWindow) {
	var guarded embeddedPolicy // only used on the main thread
	var warned sync.Once
	allow := func(address string) bool { return mayNavigate("windows", address) }
	guard := func(*application.WindowEvent) {
		var failed error
		application.InvokeSync(func() {
			view, err := webView2Of(window)
			if err != nil {
				failed = err
				return
			}
			// Wails makes a new wrapper if the WebView2 fails, so the rules are set once for each.
			if view == nil || view == guarded {
				return
			}
			guarded = view
			// The rule about navigation is set before anything that can fail. The function to
			// remove the rules again is not needed.
			if _, err := view.EmbeddedPolicy(allow); err != nil {
				log.Printf("new windows and downloads are not blocked: %v", err)
			}
		})
		if failed != nil {
			warned.Do(func() { warnUnguarded(window, failed) })
		}
	}
	window.OnWindowEvent(events.Common.WindowRuntimeReady, guard)
	window.OnWindowEvent(events.Windows.WebViewNavigationCompleted, guard)
}

// warnUnguarded tells the user, because a build with a window shows its log nowhere.
func warnUnguarded(window *application.WebviewWindow, err error) {
	log.Printf("cannot keep the window on the page of the app: %v", err)
	application.Get().Dialog.Warning().
		SetTitle("FoxTerm is less protected").
		SetMessage("FoxTerm could not stop its window from opening other pages. " +
			"Do not drag links or files into the window, and please report this.\n\n" + err.Error()).
		AttachToWindow(window).
		Show()
}
