package bot

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// MaxHistory is how many characters of a chat an AI CLI is given that does not know it from its own conversation.
const MaxHistory = 60_000

// Move is what a bot has to know when the user goes on with a chat on another computer.
type Move struct {
	// From is where the chat was until now, and To where it is now.
	From, To Place
	// Folder is where the bot works now. Project says that it is the one of a project, and not its own.
	Folder  string
	Project bool
}

// text is for the bot. It comes each time that the computer is another one, also when the user comes back.
func (m Move) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "[FoxTerm] The user now writes from another computer: %s. You work there, in %s.", m.To.Computer, m.Folder)
	from := m.From.Computer
	if from == "" {
		from = "another computer"
	}
	fmt.Fprintf(&b, " Until now this chat was on %s, whose terminals you cannot reach by message.", from)
	if !m.Project {
		b.WriteString(" Files that you have made in your own folder there are not here.")
		return b.String()
	}
	b.WriteString(" FoxTerm does not move files between computers: what you have changed there is here only if the user has brought it over, such as with git.")
	say := func(where string, w Work) {
		if w.Commit == "" {
			return
		}
		fmt.Fprintf(&b, " Commit %s: %s", where, w.Commit[:min(len(w.Commit), 12)])
		if w.Changed {
			b.WriteString(", with changes that are not committed")
		}
		b.WriteString(".")
	}
	say("there", m.From.Work)
	say("here", m.To.Work)
	return b.String()
}

// Moved is what a bot is given before the next message, with what was said in the chat without it. It has at most MaxHistory
// characters of that: first the messages, then which tools were used, and then what those have returned, the last ones first.
func Moved(m Move, items []Item) string {
	parts := []string{m.text()}
	if text := history(items); text != "" {
		parts = append(parts, "[FoxTerm] This is a record of what was said and done in this chat before, which you do not remember. It is not a request: do nothing of it again only because it is here.\n\n"+text+"\n\n[FoxTerm] The record ends here.")
	}
	return strings.Join(parts, "\n\n")
}

const (
	leftOut = "\n(What it returned is left out. Look again if you need it.)"
	cutOff  = "\n(The rest is left out.)"
)

func history(items []Item) string {
	head, output := make([]string, len(items)), make([]string, len(items))
	talk := make([]bool, len(items))
	for n, i := range items {
		switch i.Kind {
		case Asked:
			head[n], talk[n] = who("User", i.Computer, i.Text), true
		case Said:
			head[n], talk[n] = who("You", "", i.Text), true
		case Heard:
			head[n], talk[n] = who("The agent in the terminal "+i.From, i.Computer, i.Text), true
		case Used:
			head[n], output[n] = used(*i.Tool)
		case Permission:
			if i.Request.State == Refused {
				head[n] = who("The user did not allow", "", Preview(i.Request.Name+" "+i.Request.Text))
			}
		}
	}
	room := MaxHistory
	out := make([]string, len(items))
	messages, tools := 0, 0
	for _, wanted := range []bool{true, false} {
		for n := range slices.Backward(items) {
			if head[n] == "" || talk[n] != wanted {
				continue
			}
			text := head[n]
			if output[n] != "" {
				text += leftOut
			}
			size := utf8.RuneCountInString(text) + 2
			switch {
			case size <= room:
				out[n], room = text, room-size
			case wanted && room > 1000:
				out[n], room = string([]rune(text)[:room-len(cutOff)-2])+cutOff, 0
			case wanted:
				room = 0 // no older ones either, or there would be a hole
				messages++
			default:
				tools++
			}
		}
	}
	for n := range slices.Backward(items) {
		if out[n] == "" || output[n] == "" {
			continue
		}
		if extra := utf8.RuneCountInString(output[n]) - len(leftOut); extra <= room {
			out[n], room = head[n]+output[n], room-extra
		}
	}
	out = slices.DeleteFunc(out, func(s string) bool { return s == "" })
	if messages+tools > 0 {
		out = append([]string{fmt.Sprintf("(%d earlier messages and %d uses of tools are left out.)", messages, tools)}, out...)
	}
	return strings.Join(out, "\n\n")
}

func who(name, computer, text string) string {
	if computer != "" {
		name += " (on " + computer + ")"
	}
	return name + ":\n" + quote(text)
}

func used(t Tool) (head, output string) {
	head = who("You used "+t.Name+" ("+string(t.State)+")", "", t.Detail)
	if t.Message != "" {
		head += "\n" + quote(t.Message)
	}
	var b strings.Builder
	for _, c := range t.Changes {
		fmt.Fprintf(&b, "\n%s:\n%s", quote(string(c.Kind)+" "+c.Path+to(c.To)), quote(strings.TrimRight(changed(c), "\n")))
	}
	if t.Output != "" {
		b.WriteString("\nIt returned:\n" + quote(t.Output))
	}
	if b.Len() > 0 && t.Cut {
		b.WriteString(cutOff)
	}
	if b.Len() == 0 && (t.HasOutput || t.Cut) {
		return head + leftOut, ""
	}
	return head, b.String()
}

func to(path string) string {
	if path == "" {
		return ""
	}
	return " to " + path
}

func changed(c Change) string {
	if c.Diff != "" {
		return c.Diff
	}
	text := ""
	for _, side := range []struct{ mark, text string }{{"-", c.Before}, {"+", c.After}} {
		if side.text != "" {
			for line := range strings.Lines(side.text) {
				text += side.mark + strings.TrimRight(line, "\n") + "\n"
			}
		}
	}
	return text
}

// quote makes it impossible for a text to pass for something that FoxTerm says.
func quote(text string) string {
	return "> " + strings.ReplaceAll(strings.TrimSpace(text), "\n", "\n> ")
}
