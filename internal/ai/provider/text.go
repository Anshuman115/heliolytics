package provider

import "strings"

const (
	thinkOpen  = "<think>"
	thinkClose = "</think>"
	blank      = " \t\r\n"
)

// answerText collects the answer and passes it on. Some local models put their
// reasoning in front of it as <think>...</think>; that part is dropped.
type answerText struct {
	emit  func(string)
	all   strings.Builder
	held  string
	state int
}

const (
	textStart = iota
	textThinking
	textAfterThinking
	textAnswer
)

func (t *answerText) add(piece string) {
	if t.state == textAnswer {
		t.pass(piece)
		return
	}
	t.held += piece
	if t.state == textStart {
		begin := strings.TrimLeft(t.held, blank)
		if strings.HasPrefix(begin, thinkOpen) {
			t.state, t.held = textThinking, begin[len(thinkOpen):]
		} else if strings.HasPrefix(thinkOpen, begin) {
			return
		} else {
			t.release()
			return
		}
	}
	if t.state == textThinking {
		_, after, found := strings.Cut(t.held, thinkClose)
		if !found {
			t.held = t.held[max(0, len(t.held)-len(thinkClose)+1):]
			return
		}
		t.state, t.held = textAfterThinking, after
	}
	if t.held = strings.TrimLeft(t.held, blank); t.held != "" {
		t.release()
	}
}

// finish passes on a short text that only looked like the start of a block.
func (t *answerText) finish() {
	if t.state == textStart {
		t.release()
	}
}

func (t *answerText) release() {
	held := t.held
	t.state, t.held = textAnswer, ""
	t.pass(held)
}

func (t *answerText) pass(piece string) {
	if piece != "" {
		t.all.WriteString(piece)
		t.emit(piece)
	}
}

func (t *answerText) String() string { return t.all.String() }
