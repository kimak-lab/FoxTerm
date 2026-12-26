package client

import (
	"errors"
	"strings"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/shared"
)

func TestCommentsOfAnotherComputer(t *testing.T) {
	a := newApp(t)
	a.useFakeShell()
	p, err := a.manager.CreateProject("work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell})
	if err != nil {
		t.Fatal(err)
	}
	id := "h1:" + info.ID
	writer, _ := a.drafting()
	reader, _ := a.drafting()
	counts := func() []api.CommentCount { list, _ := reader.CommentCounts(); return list }
	eventually(t, "the host has said", func() bool { _, ok := reader.CommentCounts(); return ok })

	start := time.Now()
	if err := writer.AddComment(api.CommentAddArgs{Terminal: id, Quote: "  indented", Text: " hello\r\n"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the count", func() bool { list := counts(); return len(list) == 1 && list[0].Terminal == id && list[0].Open == 1 })
	if since := time.Since(start); since > time.Second {
		t.Error("after", since)
	}
	got, err := reader.Comments(id)
	if err != nil || len(got.Threads) != 1 || got.Threads[0].Quote != "  indented" || got.Threads[0].Comments[0].Text != "hello" {
		t.Fatalf("%+v %v", got, err)
	}
	thread := got.Threads[0]
	if err := reader.ResolveComment(api.CommentResolveArgs{Terminal: id, Thread: thread.ID, Resolved: true}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "resolved", func() bool { list := counts(); return len(list) == 1 && list[0].Open == 0 })
	// What the host would end the connection for is not sent.
	if err := writer.AddComment(api.CommentAddArgs{Terminal: id, Text: strings.Repeat("x", shared.MaxCommentRunes+1)}); !errors.Is(err, shared.ErrCommentSize) {
		t.Fatal(err)
	}
	if err := reader.DeleteComment(api.CommentDeleteArgs{Terminal: id, Thread: thread.ID, Comment: thread.Comments[0].ID}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "gone", func() bool { list, ok := reader.CommentCounts(); return ok && len(list) == 0 })
}

// A host of an earlier version is not asked anything about comments.
func TestCommentsWithAnEarlierHost(t *testing.T) {
	s := newStranger(t, api.FeatureAgents, api.FeaturePresence, api.FeatureControl, api.FeatureDrafts)
	s.set("projects", struct{}{})
	c := Start(Config{Host: s.host("Old"), Key: newKey(t), App: "client", Open: s.open, OnOutput: func(session.Output) {}, OnChange: func() {}})
	t.Cleanup(c.Close)
	eventually(t, "online", isOnline(c))
	_, list := c.Comments("h:x")
	for _, err := range []error{list, c.AddComment(api.CommentAddArgs{Terminal: "h:x", Text: "x"}),
		c.ResolveComment(api.CommentResolveArgs{Terminal: "h:x"}), c.DeleteComment(api.CommentDeleteArgs{Terminal: "h:x"})} {
		if err != errNoComments {
			t.Error(err)
		}
	}
	if _, ok := c.CommentCounts(); ok {
		t.Error("it has comments")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, op := range s.asked {
		if strings.HasPrefix(op, "comment") {
			t.Error("asked", op)
		}
	}
}
