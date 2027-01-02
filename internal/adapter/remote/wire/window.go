package wire

import "time"

const (
	// A window starts at minConnWindow, and stays between the two.
	minConnWindow = 128 << 10
	maxConnWindow = 4 << 20
	// targetDelay is how long bytes may wait on their way. A window grows while they wait for less, and
	// shrinks while they wait for more.
	targetDelay = 10 * time.Millisecond
	// Small writes that follow each other share one note of the time of sending, see Window.marks.
	markEvery = time.Millisecond
	markBytes = 4 << 10
)

// Window limits how many bytes of a connection are on their way, so that they do not hold up what else
// goes over the same network, such as what is typed. The other side has to say how many have arrived.
//
// It has no lock of its own. The zero Window is not usable, see NewWindow.
type Window struct {
	size int
	// inFlight counts the bytes that were sent and have not arrived, as far as this side knows.
	inFlight    int
	sent, acked int
	// marks has when the bytes up to a count were sent.
	marks []mark
	// base is the shortest time from sending bytes until the other side has said that they arrived.
	base time.Duration
}

// mark says when the bytes from the mark before it up to end were sent.
type mark struct {
	end, size int
	at        time.Time
}

func NewWindow() Window { return Window{size: minConnWindow} }

// HasRoom reports whether n more bytes may be sent now. Something is always allowed if nothing is on its
// way, however small the window is.
func (w *Window) HasRoom(n int) bool { return w.inFlight == 0 || w.inFlight+n <= w.size }

// Late reports whether something was sent more than slack before it should have arrived.
func (w *Window) Late(slack time.Duration, now time.Time) bool {
	return len(w.marks) > 0 && now.Sub(w.marks[0].at) > w.base+slack
}

// Sent notes that n more bytes were sent. Few bytes that follow each other closely share a mark, so that
// a program that writes byte by byte does not make many of them. Larger writes keep their own time, which
// is more exact.
func (w *Window) Sent(n int, now time.Time) {
	w.inFlight += n
	w.sent += n
	if i := len(w.marks) - 1; i >= 0 {
		if last := &w.marks[i]; now.Sub(last.at) < markEvery && last.size+n <= markBytes {
			last.end, last.size = w.sent, last.size+n
			return
		}
	}
	w.marks = append(w.marks, mark{w.sent, n, now})
}

// Arrived takes what the other side says, and changes the size of the window. It grows while bytes take
// about as long as the fastest ones, and shrinks when they wait in a queue on the way. It reports false
// if more would have arrived than was sent.
func (w *Window) Arrived(n int, now time.Time) bool {
	if n <= 0 || n > w.inFlight {
		return false
	}
	w.inFlight -= n
	w.acked += n
	i := 0
	for i < len(w.marks) && w.marks[i].end <= w.acked {
		i++
	}
	if i == 0 {
		return true
	}
	rtt := now.Sub(w.marks[i-1].at)
	w.marks = w.marks[i:]
	if w.base == 0 || rtt < w.base {
		w.base = rtt
	}
	off := float64(targetDelay-(rtt-w.base)) / float64(targetDelay)
	off = max(-1, min(1, off))
	w.size = max(minConnWindow, min(maxConnWindow, w.size+int(off*float64(n)/4)))
	return true
}
