package store

import (
	"context"
	"errors"
	"time"

	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// ChatGPT is the one ChatGPT sign-in. HostID names this server to OpenAI and is
// never replaced. Every other field is zero while signed out.
type ChatGPT struct {
	HostID      string
	ClientID    string
	Subject     string
	Email       string
	Secret      []byte
	ExpiresAt   time.Time
	NeedsSignIn bool
}

// ChatGPT returns the zero value before the first sign-in was started.
func (s *Store) ChatGPT(ctx context.Context) (ChatGPT, error) {
	row, err := s.q.SelectChatGPT(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return ChatGPT{}, nil
	}
	if err != nil {
		return ChatGPT{}, err
	}
	return ChatGPT{
		HostID: row.HostID, ClientID: row.ClientID.String, Subject: row.Subject.String, Email: row.Email.String,
		Secret: row.Secret, ExpiresAt: row.ExpiresAt.Time, NeedsSignIn: row.NeedsSignIn,
	}, nil
}

// ChatGPTHost is ChatGPT, and makes the host ID on the first call.
func (s *Store) ChatGPTHost(ctx context.Context) (ChatGPT, error) {
	if err := s.q.AddChatGPTHost(ctx); err != nil {
		return ChatGPT{}, err
	}
	return s.ChatGPT(ctx)
}

// SaveChatGPT replaces everything but the host ID.
func (s *Store) SaveChatGPT(ctx context.Context, c ChatGPT) error {
	return s.q.UpdateChatGPT(ctx, db.UpdateChatGPTParams{
		ClientID: textValue(c.ClientID), Subject: textValue(c.Subject), Email: textValue(c.Email),
		Secret:      c.Secret,
		ExpiresAt:   pgtype.Timestamptz{Time: c.ExpiresAt, Valid: !c.ExpiresAt.IsZero()},
		NeedsSignIn: c.NeedsSignIn,
	})
}
