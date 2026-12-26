package wire

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	big := bytes.Repeat([]byte("0123456789"), 300_000)
	type result struct {
		data []byte
		err  error
	}
	for name, c := range map[string]struct {
		body io.Reader
		take func(*Mux, uint32) ([]byte, error)
		want error
		data []byte
	}{
		"empty":     {bytes.NewReader(nil), func(m *Mux, id uint32) ([]byte, error) { return TakeAll(m, id, 0) }, nil, nil},
		"whole":     {bytes.NewReader(big), func(m *Mux, id uint32) ([]byte, error) { return TakeAll(m, id, len(big)) }, nil, big},
		"too large": {bytes.NewReader(big), func(m *Mux, id uint32) ([]byte, error) { return TakeAll(m, id, len(big)-1) }, ErrLoadTooLarge, nil},
		"broken": {io.MultiReader(bytes.NewReader(big), Written(func(io.Writer) error { return errors.New("the disk") })),
			func(m *Mux, id uint32) ([]byte, error) { return TakeAll(m, id, 2*len(big)) }, ErrBroken, nil},
		"stream": {Written(func(w io.Writer) error { _, err := w.Write(big); return err }), func(m *Mux, id uint32) ([]byte, error) { return TakeStream(m, id, io.ReadAll) }, nil, big},
		"broken stream": {Written(func(w io.Writer) error { _, _ = w.Write(big); return errors.New("the disk") }),
			func(m *Mux, id uint32) ([]byte, error) { return TakeStream(m, id, io.ReadAll) }, ErrBroken, nil},
		"stream that nobody wants": {bytes.NewReader(big), func(m *Mux, id uint32) ([]byte, error) {
			return TakeStream(m, id, func(io.Reader) ([]byte, error) { return nil, io.ErrShortBuffer })
		}, io.ErrShortBuffer, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := make(chan result, 1)
			a, _ := pipeStreams(t, func(b *end, id uint32) {
				go func() { data, err := c.take(b.mux, id); got <- result{data, err} }()
			})
			id, err := a.mux.Open(func(id uint32) error { return a.w.JSON(control{Type: "open", ID: id}) })
			if err != nil {
				t.Fatal(err)
			}
			sent := make(chan struct{})
			go func() { GiveAll(a.mux, id, c.body); close(sent) }()
			select {
			case r := <-got:
				if !errors.Is(r.err, c.want) || r.err == nil && !bytes.Equal(r.data, c.data) {
					t.Errorf("%d bytes, %v", len(r.data), r.err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("it does not end")
			}
			select {
			case <-sent:
			case <-time.After(10 * time.Second):
				t.Fatal("the sender does not end")
			}
		})
	}
}
