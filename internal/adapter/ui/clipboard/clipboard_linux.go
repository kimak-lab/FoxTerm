//go:build !server

// Package clipboard is the clipboard of this computer for package client. The one of Wails only has text, and
// tells nobody when something is copied.
package clipboard

/*
#cgo pkg-config: gtk4
#include <gtk/gtk.h>

// These are in calls_linux.go. The numbers tell apart what is asked for.
extern void foxtermClipChanged(void);
extern int foxtermClipRead(guint64 id, void *data, gsize size, int state);
extern void foxtermClipWanted(guint64 offer, char *mime, void *task);
extern void foxtermClipForget(guint64 offer);

// A provider that asks for its contents when somebody wants them. Its class is made without the macros for
// that, which would add functions with a name for the whole program.
typedef struct {
	GdkContentProvider parent;
	guint64 offer;
	GdkContentFormats *formats;
} Offer;

static GdkContentFormats *offer_formats(GdkContentProvider *p) { return gdk_content_formats_ref(((Offer *)p)->formats); }

static void offer_write(GdkContentProvider *p, const char *mime, GOutputStream *to, int priority, GCancellable *stop, GAsyncReadyCallback done, gpointer data) {
	GTask *task = g_task_new(p, stop, done, data);
	g_task_set_priority(task, priority);
	g_task_set_task_data(task, g_object_ref(to), g_object_unref);
	foxtermClipWanted(((Offer *)p)->offer, (char *)mime, task);
}

static gboolean offer_written(GdkContentProvider *p, GAsyncResult *result, GError **error) { return g_task_propagate_boolean(G_TASK(result), error); }

static gpointer offer_parent;

static void offer_finalize(GObject *o) {
	foxtermClipForget(((Offer *)o)->offer);
	gdk_content_formats_unref(((Offer *)o)->formats);
	G_OBJECT_CLASS(offer_parent)->finalize(o);
}

static void offer_class(gpointer class, gpointer data) {
	offer_parent = g_type_class_peek_parent(class);
	G_OBJECT_CLASS(class)->finalize = offer_finalize;
	GdkContentProviderClass *c = GDK_CONTENT_PROVIDER_CLASS(class);
	c->ref_formats = offer_formats;
	c->write_mime_type_async = offer_write;
	c->write_mime_type_finish = offer_written;
}

static GType offer_type(void) {
	static GType type = 0;
	if (type == 0)
		type = g_type_register_static_simple(GDK_TYPE_CONTENT_PROVIDER, "FoxTermClipOffer", sizeof(GdkContentProviderClass), offer_class, sizeof(Offer), NULL, 0);
	return type;
}

static GdkClipboard *board(void) {
	GdkDisplay *d = gdk_display_get_default();
	return d == NULL ? NULL : gdk_display_get_clipboard(d);
}

static gboolean is_ours(GdkClipboard *b) {
	GdkContentProvider *p = gdk_clipboard_get_content(b);
	return p != NULL && G_TYPE_CHECK_INSTANCE_TYPE(p, offer_type());
}

static void on_changed(GdkClipboard *b, gpointer data) { foxtermClipChanged(); }

static void clip_follow(void) {
	if (board() != NULL)
		g_signal_connect(board(), "changed", G_CALLBACK(on_changed), NULL);
}

// clip_types returns the types of what another program has copied, or this app in one of its windows. It is NULL
// for what was offered here. The caller frees it.
static char **clip_types(void) {
	GdkClipboard *b = board();
	if (b == NULL || is_ours(b))
		return NULL;
	return g_strdupv((char **)gdk_content_formats_get_mime_types(gdk_clipboard_get_formats(b), NULL));
}

static void clip_offer(guint64 id, char **types) {
	GdkClipboard *b = board();
	if (b == NULL) {
		foxtermClipForget(id);
		return;
	}
	Offer *o = g_object_new(offer_type(), NULL);
	o->offer = id;
	o->formats = gdk_content_formats_new((const char **)types, g_strv_length(types));
	gdk_clipboard_set_content(b, GDK_CONTENT_PROVIDER(o));
	g_object_unref(o);
}

static void clip_empty(void) {
	if (board() != NULL && is_ours(board()))
		gdk_clipboard_set_content(board(), NULL);
}

static void on_given(GObject *to, GAsyncResult *result, gpointer data) {
	GTask *task = data;
	GError *error = NULL;
	if (g_output_stream_write_all_finish(G_OUTPUT_STREAM(to), result, NULL, &error))
		g_task_return_boolean(task, TRUE);
	else
		g_task_return_error(task, error);
	g_object_unref(task);
}

// clip_give ends what offer_write has started, and frees data later. Without data, nothing is pasted.
static void clip_give(void *t, void *data, gsize size, int ok) {
	GTask *task = t;
	if (!ok) {
		g_task_return_new_error(task, G_IO_ERROR, G_IO_ERROR_FAILED, "it is not there anymore");
		g_object_unref(task);
		return;
	}
	g_object_set_data_full(G_OBJECT(task), "contents", data, g_free);
	g_output_stream_write_all_async(g_task_get_task_data(task), data, size, g_task_get_priority(task), g_task_get_cancellable(task), on_given, task);
}

typedef struct {
	guint64 id;
	GCancellable *stop;
	GInputStream *from;
} Reading;

static void reading_end(Reading *r, int state) {
	foxtermClipRead(r->id, NULL, 0, state);
	if (r->from != NULL) {
		g_input_stream_close_async(r->from, G_PRIORITY_DEFAULT, NULL, NULL, NULL);
		g_object_unref(r->from);
	}
	g_object_unref(r->stop);
	g_free(r);
}

static void on_part(GObject *from, GAsyncResult *result, gpointer data) {
	Reading *r = data;
	GBytes *part = g_input_stream_read_bytes_finish(G_INPUT_STREAM(from), result, NULL);
	if (part == NULL) {
		reading_end(r, -1);
		return;
	}
	gsize size;
	gconstpointer body = g_bytes_get_data(part, &size);
	int more = size > 0 && foxtermClipRead(r->id, (void *)body, size, 0);
	g_bytes_unref(part);
	if (more)
		g_input_stream_read_bytes_async(r->from, 256 << 10, G_PRIORITY_DEFAULT, r->stop, on_part, r);
	else
		reading_end(r, 1);
}

static void on_read(GObject *b, GAsyncResult *result, gpointer data) {
	Reading *r = data;
	r->from = gdk_clipboard_read_finish(GDK_CLIPBOARD(b), result, NULL, NULL);
	if (r->from == NULL)
		reading_end(r, -1);
	else
		g_input_stream_read_bytes_async(r->from, 256 << 10, G_PRIORITY_DEFAULT, r->stop, on_part, r);
}

// clip_read reads the contents as one type. The caller frees what it returns, which can stop it.
static GCancellable *clip_read(guint64 id, char *type) {
	GCancellable *stop = g_cancellable_new();
	GdkClipboard *b = board();
	if (b == NULL || is_ours(b)) {
		foxtermClipRead(id, NULL, 0, -1);
		return stop;
	}
	Reading *r = g_new0(Reading, 1);
	r->id = id;
	r->stop = g_object_ref(stop);
	const char *types[] = {type, NULL};
	gdk_clipboard_read_async(b, types, G_PRIORITY_DEFAULT, stop, on_read, r);
	return stop;
}
*/
import "C"

import (
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"sync"
	"time"
	"unsafe"

	"foxterm/internal/domain/screen"
)

// readTimeout is how long another program may take to hand over what it has copied.
const readTimeout = 30 * time.Second

// Board is the clipboard. There is one for the app.
type Board struct {
	// run runs something on the main thread, soon. Everything of GTK happens there.
	run func(func())

	follow sync.Once
	// telling is held while the watchers are told, so that the last change is told last.
	telling sync.Mutex

	mu      sync.Mutex
	change  int // counts the changes
	types   []string
	next    uint64
	offers  map[uint64]func(context.Context, screen.ClipKind) ([]byte, error)
	reads   map[uint64]*reading
	watch   map[int]func([]screen.ClipKind)
	watched int
}

type reading struct {
	data []byte
	max  int
	err  error
	done chan struct{}
}

// board is the one that the calls from GTK go to.
var board *Board

// New returns the clipboard. run has to run a function on the main thread, without waiting for it.
func New(run func(func())) *Board {
	board = &Board{run: run, offers: map[uint64]func(context.Context, screen.ClipKind) ([]byte, error){}, reads: map[uint64]*reading{}, watch: map[int]func([]screen.ClipKind){}}
	return board
}

func (b *Board) start() {
	b.follow.Do(func() { b.run(func() { C.clip_follow(); b.look() }) })
}

// look reads the types that are there now. It returns false for what was offered here.
func (b *Board) look() (types []string, change int, ok bool) {
	list := C.clip_types()
	if list != nil {
		for _, t := range unsafe.Slice(list, C.g_strv_length(list)) {
			types = append(types, C.GoString(t))
		}
		C.g_strfreev(list)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.types = types
	return types, b.change, list != nil
}

func (b *Board) Watch(fn func([]screen.ClipKind)) (stop func()) {
	b.start()
	b.mu.Lock()
	defer b.mu.Unlock()
	id := b.watched
	b.watched++
	b.watch[id] = fn
	return func() { b.mu.Lock(); delete(b.watch, id); b.mu.Unlock() }
}

func (b *Board) changed() {
	b.mu.Lock()
	b.change++
	b.mu.Unlock()
	if types, change, ok := b.look(); ok {
		go b.tell(types, change, func() []func([]screen.ClipKind) { return slices.Collect(maps.Values(b.watch)) })
	}
}

func (b *Board) Now(fn func([]screen.ClipKind)) {
	b.start()
	b.run(func() {
		if types, change, ok := b.look(); ok {
			go b.tell(types, change, func() []func([]screen.ClipKind) { return []func([]screen.ClipKind){fn} })
		}
	})
}

// tell tells what was copied, unless there is something newer. to is called with mu held.
func (b *Board) tell(types []string, change int, to func() []func([]screen.ClipKind)) {
	kinds := screen.KindsOf(types, func() bool {
		list, err := b.Read(context.Background(), screen.ClipFiles)
		return err == nil && screen.HasFiles(list)
	})
	b.telling.Lock()
	defer b.telling.Unlock()
	b.mu.Lock()
	var list []func([]screen.ClipKind)
	if b.change == change {
		list = to()
	}
	b.mu.Unlock()
	for _, fn := range list {
		fn(kinds)
	}
}

func (b *Board) Read(ctx context.Context, kind screen.ClipKind) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	b.mu.Lock()
	mime := screen.TypeOf(kind, b.types)
	b.next++
	id, r := b.next, &reading{max: kind.Max(), done: make(chan struct{})}
	if mime != "" {
		b.reads[id] = r
	}
	b.mu.Unlock()
	if mime == "" {
		return nil, screen.ErrClipGone
	}
	b.run(func() {
		name := C.CString(mime)
		defer C.free(unsafe.Pointer(name))
		stop := C.clip_read(C.guint64(id), name)
		go func() {
			select {
			case <-r.done:
			case <-ctx.Done():
			}
			b.run(func() {
				C.g_cancellable_cancel(stop)
				C.g_object_unref(C.gpointer(stop))
			})
		}()
	})
	select {
	case <-r.done:
		return r.data, r.err
	case <-ctx.Done():
		b.mu.Lock()
		delete(b.reads, id)
		b.mu.Unlock()
		return nil, ctx.Err()
	}
}

// part takes a part of what Read has asked for. state is 0 for more, 1 for the end, and -1 for an error. It
// reports whether more is wanted.
func (b *Board) part(id uint64, data []byte, state int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.reads[id]
	if r == nil {
		return false
	}
	switch {
	case state < 0:
		r.err = errors.New("The program that has copied it did not hand it over.")
	case len(r.data)+len(data) > r.max:
		r.data, r.err = nil, screen.ErrClipTooLarge
	case state == 0:
		r.data = append(r.data, data...)
		return true
	}
	delete(b.reads, id)
	close(r.done)
	return false
}

func (b *Board) Offer(kinds []screen.ClipKind, give func(context.Context, screen.ClipKind) ([]byte, error)) error {
	b.start()
	types := screen.OfferTypes(kinds)
	if len(types) == 0 {
		b.run(func() { C.clip_empty() })
		return nil
	}
	b.mu.Lock()
	b.next++
	id := b.next
	b.offers[id] = give
	b.mu.Unlock()
	b.run(func() {
		list := make([]*C.char, len(types)+1)
		for i, t := range types {
			list[i] = C.CString(t)
			defer C.free(unsafe.Pointer(list[i]))
		}
		C.clip_offer(C.guint64(id), &list[0])
	})
	return nil
}

func (b *Board) forget(id uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.offers, id)
}

// wanted gives a program what was offered, once it is there.
func (b *Board) wanted(id uint64, mime string, task unsafe.Pointer) {
	b.mu.Lock()
	give := b.offers[id]
	b.mu.Unlock()
	go func() {
		var data []byte
		err := screen.ErrClipGone
		if kind := screen.KindOf(mime); give != nil && kind != "" {
			data, err = give(context.Background(), kind)
		}
		if err != nil {
			log.Printf("nothing was pasted: %v", err)
		}
		b.run(func() {
			var body unsafe.Pointer
			if err == nil {
				body = unsafe.Pointer(C.g_malloc(C.gsize(len(data) + 1))) // never NULL
				copy(unsafe.Slice((*byte)(body), len(data)), data)
			}
			C.clip_give(task, body, C.gsize(len(data)), C.int(map[bool]int{true: 1}[err == nil]))
		})
	}()
}
