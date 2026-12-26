package wire

import (
	"bytes"
	"io"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestFrames(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, 100)
	if err := w.JSON(map[string]int{"id": 1}); err != nil {
		t.Fatal(err)
	}
	if err := w.Output(7, []byte("\x00\xffx")); err != nil {
		t.Fatal(err)
	}
	if err := w.Output(1<<32-1, nil); err != nil {
		t.Fatal(err)
	}
	if want := "\x00\x00\x00\x08\x00{\"id\":1}\x00\x00\x00\x07\x01\x00\x00\x00\x07\x00\xffx\x00\x00\x00\x04\x01\xff\xff\xff\xff"; b.String() != want {
		t.Fatalf("%q", b.String())
	}

	r := NewReader(&b, 100)
	kind, body, err := r.Next()
	if kind != JSON || string(body) != `{"id":1}` || err != nil {
		t.Fatal(kind, string(body), err)
	}
	for _, want := range []struct {
		watch uint32
		data  string
	}{{7, "\x00\xffx"}, {1<<32 - 1, ""}} {
		kind, body, err = r.Next()
		if kind != Output || err != nil {
			t.Fatal(kind, err)
		}
		if watch, data, err := ParseOutput(body); watch != want.watch || string(data) != want.data || err != nil {
			t.Fatal(watch, data, err)
		}
	}
	if _, _, err := r.Next(); err != io.EOF {
		t.Fatal(err)
	}
}

func TestBadFrames(t *testing.T) {
	for name, input := range map[string]string{
		"header cut off": "\x00\x00\x00",
		"body cut off":   "\x00\x00\x00\x05\x00abc",
		"no body":        "\x00\x00\x00\x05\x00",
		"too large":      "\x00\x00\x00\x0b\x00" + strings.Repeat("x", 11),
		"unknown kind":   "\x00\x00\x00\x01\x02x",
	} {
		if _, _, err := NewReader(strings.NewReader(input), 10).Next(); err == nil || err == io.EOF {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := ParseOutput([]byte("abc")); err == nil {
		t.Error("a short output frame was accepted")
	}
	var b bytes.Buffer
	w := NewWriter(&b, 10)
	if w.JSON(strings.Repeat("x", 9)) == nil || w.Output(1, make([]byte, 7)) == nil || b.Len() > 0 {
		t.Error("a frame was sent that the other side refuses")
	}
}

// A header alone must not make the host reserve memory.
func TestHeaderReservesNothing(t *testing.T) {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 100 {
		_, _, _ = NewReader(strings.NewReader("\x00\x7f\xff\xff\x00abc"), MaxToClient).Next()
	}
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
		t.Errorf("%d bytes were reserved", n)
	}
}

func TestDecode(t *testing.T) {
	type message struct {
		Op string `json:"op"`
	}
	var m message
	if err := Decode([]byte(`{"op":"ping"} `), &m); err != nil || m.Op != "ping" {
		t.Error(m, err)
	}
	for _, body := range []string{`{"op":"ping","force":true}`, `{"op":"ping"}{}`, `{"op":"ping"} x`, `{"op":1}`, `{`, ``} {
		if Decode([]byte(body), &m) == nil {
			t.Errorf("%s was accepted", body)
		}
	}
}

func FuzzReader(f *testing.F) {
	const limit = 64
	f.Add([]byte("\x00\x00\x00\x08\x00{\"id\":1}\x00\x00\x00\x07\x01\x00\x00\x00\x07\x00\xffx"))
	f.Add([]byte("\x00\x00\x00\x05\x00abc"))
	f.Add([]byte("\xff\xff\xff\xff\x00"))
	f.Add([]byte("\x00\x00\x00\x00\x02"))
	f.Fuzz(func(t *testing.T, input []byte) {
		r := NewReader(bytes.NewReader(input), limit)
		var again bytes.Buffer
		w := NewWriter(&again, limit)
		for {
			kind, body, err := r.Next()
			if err != nil {
				// Everything until the bad frame was read, and nothing of it was changed.
				if !bytes.HasPrefix(input, again.Bytes()) || err == io.EOF && again.Len() != len(input) {
					t.Fatalf("read %q from %q: %v", again.Bytes(), input, err)
				}
				return
			}
			if len(body) > limit {
				t.Fatalf("%d bytes", len(body))
			}
			if kind == Output {
				if watch, data, err := ParseOutput(body); err == nil {
					if err := w.Output(watch, data); err != nil {
						t.Fatal(err)
					}
					continue
				}
			}
			if err := w.write(kind, body); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestScreenFrames(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, MaxToClient)
	want := ScreenPart{First: true, Key: true, Width: 1920, Height: 1080, Data: []byte("abc")}
	if err := w.Screen(want); err != nil {
		t.Fatal(err)
	}
	// Only a connection for the screen takes them.
	r := NewReader(bytes.NewReader(b.Bytes()), MaxToClient)
	r.AllowStreams()
	if _, _, err := r.Next(); err == nil {
		t.Error("a screen frame was accepted")
	}
	r = NewReader(&b, MaxToClient)
	r.AllowScreens()
	kind, body, err := r.Next()
	if kind != Screen || err != nil {
		t.Fatal(kind, err)
	}
	if got, err := ParseScreen(body); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v %v", got, err)
	}
	for _, body := range [][]byte{nil, []byte("1234"), append([]byte{8}, make([]byte, 4)...), make([]byte, screenHeader+MaxScreenData+1)} {
		if _, err := ParseScreen(body); err == nil {
			t.Errorf("a screen frame of %d bytes was accepted", len(body))
		}
	}
	if w.Screen(ScreenPart{Data: make([]byte, MaxScreenData+1)}) == nil {
		t.Error("a frame was sent that the other side refuses")
	}
}
