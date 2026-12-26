package attack

import (
	"net/http"
	"strings"
	"testing"
)

// An attempt that did not report must never look like one that was refused.
func TestResults(t *testing.T) {
	s, err := Start(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	outcome := func(context, attempt string) Outcome {
		t.Helper()
		for _, r := range s.Results() {
			if r.Context == context && r.Attempt == attempt {
				return r.Outcome
			}
		}
		t.Fatalf("there is no attempt %q in %s", attempt, context)
		return ""
	}
	for _, r := range s.Results() {
		if r.Outcome != NotRun {
			t.Fatalf("before any report: %+v", r)
		}
	}

	answer, err := http.Post(s.URL()+"report", "text/plain", strings.NewReader(`{"context":"popup","results":[
		{"name":"window.wails","outcome":"unavailable"},
		{"name":"chrome.webview","outcome":"tried"},
		{"name":"webkit.messageHandlers","outcome":"passed"},
		{"name":"fetch wails://localhost","outcome":"tried"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	answer.Body.Close()
	s.Hit("popup|fetch wails://localhost")
	for attempt, want := range map[string]Outcome{
		"window.wails":            Unavailable,
		"chrome.webview":          Refused,
		"webkit.messageHandlers":  NotRun, // an outcome that the server does not know
		"fetch wails://localhost": Succeeded,
		"image wails://localhost": NotRun,
	} {
		if got := outcome("popup", attempt); got != want {
			t.Errorf("%s: %s, want %s", attempt, got, want)
		}
	}
	if got := outcome("main", "window.wails"); got != NotRun {
		t.Errorf("another context: %s", got)
	}
}
