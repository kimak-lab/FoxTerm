package wire

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestParts(t *testing.T) {
	var b bytes.Buffer
	p := NewParts(&b)
	large := bytes.Repeat([]byte("x"), 3*maxPart+5)
	if err := errors.Join(p.Size(300, 80), p.Copy(PartOutput, bytes.NewReader(large)), p.Write(PartExit, []byte{3})); err != nil {
		t.Fatal(err)
	}
	if p.Write(PartInput, make([]byte, maxPart+1)) == nil {
		t.Error("a part that is too large was sent")
	}
	kind, data, err := ReadPart(&b)
	if cols, rows, ok := ParseSize(data); err != nil || kind != PartSize || !ok || cols != 300 || rows != 80 {
		t.Error(kind, data, err)
	}
	var got []byte
	for {
		kind, data, err = ReadPart(&b)
		if err != nil || kind != PartOutput {
			break
		}
		got = append(got, data...)
	}
	if err != nil || kind != PartExit || !bytes.Equal(data, []byte{3}) || !bytes.Equal(got, large) {
		t.Error(kind, data, err, len(got))
	}
	if _, _, err := ReadPart(&b); !errors.Is(err, io.EOF) {
		t.Error(err)
	}
	for name, body := range map[string][]byte{"cut head": {0, 0}, "cut body": {0, 0, 0, 0, 2, 1}, "too large": {0, 0xff, 0, 0, 0}} {
		if _, _, err := ReadPart(bytes.NewReader(body)); err == nil || errors.Is(err, io.EOF) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, ok := ParseSize([]byte{1}); ok {
		t.Error("a size with one byte")
	}
}

func TestDuplex(t *testing.T) {
	a, b := Duplex()
	go func() { _, _ = a.Write([]byte("to b")); _ = a.CloseWrite() }()
	if got, err := io.ReadAll(b); err != nil || string(got) != "to b" {
		t.Errorf("%q %v", got, err)
	}
	// The other direction still works.
	go func() { _, _ = b.Write([]byte("to a")); b.Close() }()
	got := make([]byte, 4)
	if _, err := io.ReadFull(a, got); err != nil || string(got) != "to a" {
		t.Errorf("%q %v", got, err)
	}
	// An end that is closed too early is not the end of the data.
	if _, err := a.Read(got); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Error(err)
	}
	if _, err := a.Write(got); err == nil {
		t.Error("it can be written to")
	}
}
