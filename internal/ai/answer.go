package ai

import (
	"context"
	"errors"
)

type Question struct {
	System    string
	History   []Message
	Text      string
	Tools     []Tool
	SessionID string
}

// Events reports progress. Reset means the text so far was not the answer and
// must be dropped. A nil field is skipped.
type Events struct {
	Text  func(piece string)
	Reset func()
	Using func(Source)
}

type Answer struct {
	Text    string
	Sources []Source
	Usage   Usage
}

// Ask runs the tool loop until the model answers. On an error the returned
// Answer still holds the text, sources and usage so far.
func Ask(ctx context.Context, model Model, q Question, on Events) (Answer, error) {
	return Answer{}, errors.New("ai.Ask: not built")
}
