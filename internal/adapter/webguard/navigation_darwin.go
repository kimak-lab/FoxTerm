//go:build darwin && cgo && !ios && !server

package webguard

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework WebKit
#import <WebKit/WebKit.h>
#import <objc/runtime.h>

extern int foxtermOwnPage(char *address);

static void decide(id self, SEL command, WKWebView *view, WKNavigationAction *action, void (^answer)(WKNavigationActionPolicy)) {
	const char *address = action.request.URL.absoluteString.UTF8String;
	answer(address != NULL && foxtermOwnPage((char *)address) ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}

// guard gives the delegate of the windows of Wails, which has none, a method that decides about
// navigations. WebKit only asks a delegate that has it when the window is made.
static int guard(void) {
	Class delegate = NSClassFromString(@"WebviewWindowDelegate");
	return delegate != nil && class_addMethod(delegate, @selector(webView:decidePolicyForNavigationAction:decisionHandler:), (IMP)decide, "v@:@@@?");
}
*/
import "C"

import (
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func keepOnOwnPages(*application.WebviewWindow) {
	if C.guard() == 0 {
		log.Print("cannot keep the window on the pages of the app")
	}
}
