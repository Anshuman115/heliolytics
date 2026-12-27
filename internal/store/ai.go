package store

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

var (
	ErrAINotFound   = errors.New("ai chat or message not found")
	ErrAIBusy       = errors.New("ai chat cannot start an answer now")
	ErrAIDailyLimit = errors.New("ai daily limit reached")
)

const (
	AIRunning = "running"
	AIDone    = "done"
	AIStopped = "stopped"
	AIFailed  = "failed"

	AIRoleUser      = "user"
	AIRoleAssistant = "assistant"

	maxAIChats       = 100
	maxAIHistory     = 20
	oneRunningAnswer = "ai_messages_one_running"
)

// AISettings is the model the owner chose. Secret is sealed: the store never
// sees the key.
type AISettings struct {
	Enabled  bool
	Briefs   bool
	Service  string
	BaseURL  string
	Model    string
	Format   string
	Secret   []byte
	KeyHint  *string
	TestedAt time.Time
	SavedAt  time.Time
}

// GetAISettings returns nil before the first save.
func (s *Store) GetAISettings(ctx context.Context) (*AISettings, error) {
	row, err := s.q.SelectAISettings(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &AISettings{
		Enabled: row.Enabled, Briefs: row.Briefs, Service: row.Service, BaseURL: row.BaseUrl,
		Model: row.Model, Format: row.Format, Secret: row.Secret, KeyHint: textVal(row.KeyHint),
		TestedAt: row.TestedAt.Time, SavedAt: row.UpdatedAt.Time,
	}, nil
}

// PutAISettings saves the model. It ignores both switches: a first save turns
// them on and a later one keeps them, except that a change to ChatGPT turns
// briefs off.
func (s *Store) PutAISettings(ctx context.Context, v AISettings) error {
	return s.q.UpsertAISettings(ctx, db.UpsertAISettingsParams{
		Service: v.Service, BaseUrl: v.BaseURL, Model: v.Model, Format: v.Format,
		Secret: v.Secret, KeyHint: textPtr(v.KeyHint), TestedAt: tsAt(v.TestedAt),
	})
}

// SetAITested records a passed test of the settings saved at savedAt.
func (s *Store) SetAITested(ctx context.Context, savedAt time.Time, format string, testedAt time.Time) error {
	return s.q.UpdateAITested(ctx, db.UpdateAITestedParams{
		Format: format, TestedAt: tsAt(testedAt), SavedAt: tsAt(savedAt),
	})
}

// SetAISwitches changes the switches that are not nil. It returns false when
// nothing is set up.
func (s *Store) SetAISwitches(ctx context.Context, enabled, briefs *bool) (bool, error) {
	changed, err := s.q.UpdateAISwitches(ctx, db.UpdateAISwitchesParams{
		Enabled: boolPtr(enabled), Briefs: boolPtr(briefs),
	})
	return changed > 0, err
}

func (s *Store) DeleteAISettings(ctx context.Context) error { return s.q.DeleteAISettings(ctx) }

// NewAIID returns a random UUID for a chat or a message.
func NewAIID() string {
	id := pgtype.UUID{Valid: true}
	_, _ = rand.Read(id.Bytes[:]) // crypto/rand.Read never returns an error
	id.Bytes[6] = id.Bytes[6]&0x0f | 0x40
	id.Bytes[8] = id.Bytes[8]&0x3f | 0x80
	return id.String()
}

// ParseAIID returns the one stored form of an ID.
func ParseAIID(text string) (string, bool) {
	id := uuidOf(text)
	return id.String(), id.Valid
}

// uuidOf is NULL, which matches no row, for text that is not a UUID.
func uuidOf(text string) pgtype.UUID {
	var id pgtype.UUID
	_ = id.Scan(text)
	return id
}

type AIChat struct {
	ID        string
	Title     string
	UpdatedAt time.Time
}

type AIMessage struct {
	ID        string
	ChatID    string
	Role      string
	Text      string
	Status    string
	Error     *string
	Sources   json.RawMessage
	CreatedAt time.Time
}

// ListAIChats returns the newest chats.
func (s *Store) ListAIChats(ctx context.Context) ([]AIChat, error) {
	rows, err := s.q.ListAIChats(ctx, maxAIChats)
	if err != nil {
		return nil, err
	}
	out := make([]AIChat, len(rows))
	for i, row := range rows {
		out[i] = AIChat{ID: row.ID.String(), Title: row.Title, UpdatedAt: row.UpdatedAt.Time}
	}
	return out, nil
}

// GetAIChat returns the title and the messages of one chat, oldest first.
func (s *Store) GetAIChat(ctx context.Context, id string) (string, []AIMessage, error) {
	title, err := s.q.SelectAIChatTitle(ctx, uuidOf(id))
	if err != nil {
		return "", nil, aiMissing(err)
	}
	rows, err := s.q.ListAIMessages(ctx, uuidOf(id))
	if err != nil {
		return "", nil, err
	}
	out := make([]AIMessage, len(rows))
	for i, row := range rows {
		out[i] = aiMessageOf(row)
	}
	return title, out, nil
}

func (s *Store) GetAIAnswer(ctx context.Context, id string) (AIMessage, error) {
	row, err := s.q.SelectAIAnswer(ctx, uuidOf(id))
	if err != nil {
		return AIMessage{}, aiMissing(err)
	}
	return aiMessageOf(db.ListAIMessagesRow(row)), nil
}

func aiMessageOf(row db.ListAIMessagesRow) AIMessage {
	return AIMessage{
		ID: row.ID.String(), ChatID: row.ChatID.String(), Role: row.Role, Text: row.Text, Status: row.Status,
		Error: textVal(row.Error), Sources: row.Sources, CreatedAt: row.CreatedAt.Time,
	}
}

func aiMissing(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAINotFound
	}
	return err
}

func (s *Store) DeleteAIChat(ctx context.Context, id string) error {
	deleted, err := s.q.DeleteAIChat(ctx, uuidOf(id))
	if err == nil && deleted == 0 {
		return ErrAINotFound
	}
	return err
}

func (s *Store) DeleteAllAIChats(ctx context.Context) error { return s.q.DeleteAllAIChats(ctx) }

// AIAnswer is one answer to start. Title is set only for a new chat. Day and
// DayLimit bound how many answers may start on one day.
type AIAnswer struct {
	ChatID     string
	QuestionID string
	AnswerID   string
	Title      string
	Text       string
	Model      string
	Day        time.Time
	DayLimit   int
	History    []AITurn
}

type AITurn struct {
	Role string
	Text string
}

// StartAIAnswer saves the question and its running answer. It fills History with
// the texts before the question, oldest first.
func (s *Store) StartAIAnswer(ctx context.Context, a AIAnswer) (AIAnswer, error) {
	err := s.inTx(ctx, pgx.TxOptions{}, func(t *Tx) error {
		if a.Title != "" {
			if err := t.q.InsertAIChat(ctx, db.InsertAIChatParams{ID: uuidOf(a.ChatID), Title: a.Title}); err != nil {
				return err
			}
		} else if err := lockAIChat(ctx, t.q, a.ChatID); err != nil {
			return err
		}
		seq, err := t.q.InsertAIQuestion(ctx, db.InsertAIQuestionParams{
			ID: uuidOf(a.QuestionID), ChatID: uuidOf(a.ChatID), Text: a.Text,
		})
		if err != nil {
			return err
		}
		err = t.q.InsertAIAnswer(ctx, db.InsertAIAnswerParams{
			ID: uuidOf(a.AnswerID), ChatID: uuidOf(a.ChatID), Model: a.Model,
		})
		if err != nil {
			return aiBusy(err)
		}
		if err := countAIAnswer(ctx, t.q, a.Day, a.DayLimit); err != nil {
			return err
		}
		a.History, err = aiHistory(ctx, t.q, a.ChatID, seq)
		return err
	})
	return a, err
}

// RetryAIAnswer starts the last answer of its chat again. It fills the
// question and its History.
func (s *Store) RetryAIAnswer(ctx context.Context, a AIAnswer) (AIAnswer, error) {
	err := s.inTx(ctx, pgx.TxOptions{}, func(t *Tx) error {
		if err := lockAIChat(ctx, t.q, a.ChatID); err != nil {
			return err
		}
		restarted, err := t.q.RestartAIAnswer(ctx, db.RestartAIAnswerParams{ID: uuidOf(a.AnswerID), Model: a.Model})
		if err != nil {
			return err
		}
		if restarted == 0 {
			return ErrAIBusy
		}
		if err := countAIAnswer(ctx, t.q, a.Day, a.DayLimit); err != nil {
			return err
		}
		question, err := t.q.SelectAIQuestionOf(ctx, uuidOf(a.AnswerID))
		if err != nil {
			return err
		}
		a.QuestionID, a.Text = question.ID.String(), question.Text
		a.History, err = aiHistory(ctx, t.q, a.ChatID, question.Seq)
		return err
	})
	return a, err
}

func lockAIChat(ctx context.Context, q *db.Queries, chatID string) error {
	found, err := q.TouchAIChat(ctx, uuidOf(chatID))
	if err == nil && found == 0 {
		return ErrAINotFound
	}
	return err
}

func aiBusy(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == oneRunningAnswer {
		return ErrAIBusy
	}
	return err
}

func countAIAnswer(ctx context.Context, q *db.Queries, day time.Time, limit int) error {
	counted, err := q.CountAIAnswer(ctx, db.CountAIAnswerParams{Day: pgDate(day), MaxAnswers: int32(limit)})
	if err == nil && counted == 0 {
		return ErrAIDailyLimit
	}
	return err
}

func aiHistory(ctx context.Context, q *db.Queries, chatID string, before int64) ([]AITurn, error) {
	rows, err := q.ListAIHistory(ctx, db.ListAIHistoryParams{
		ChatID: uuidOf(chatID), BeforeSeq: before, MaxRows: maxAIHistory,
	})
	if err != nil {
		return nil, err
	}
	// Some services refuse a conversation that starts with an answer.
	for len(rows) > 0 && rows[len(rows)-1].Role == AIRoleAssistant {
		rows = rows[:len(rows)-1]
	}
	out := make([]AITurn, 0, len(rows))
	for _, row := range slices.Backward(rows) {
		out = append(out, AITurn(row))
	}
	return out, nil
}

// SaveAIProgress keeps the text of a running answer in case the server dies.
func (s *Store) SaveAIProgress(ctx context.Context, id, text string, sources json.RawMessage) error {
	return s.q.SaveAIProgress(ctx, db.SaveAIProgressParams{ID: uuidOf(id), Text: text, Sources: sources})
}

// AIResult is how an answer ended.
type AIResult struct {
	Status       string
	Error        *string
	Text         string
	Sources      json.RawMessage
	InputTokens  int64
	OutputTokens int64
}

// FinishAIAnswer saves the end of a running answer. A deleted answer has no row
// left, which is not an error.
func (s *Store) FinishAIAnswer(ctx context.Context, id string, r AIResult) error {
	return s.q.FinishAIAnswer(ctx, db.FinishAIAnswerParams{
		ID: uuidOf(id), Status: r.Status, Error: textPtr(r.Error), Text: r.Text, Sources: r.Sources,
		InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
	})
}

// InterruptAIAnswers fails every running answer. It is for a start of the
// server, when none can be running.
func (s *Store) InterruptAIAnswers(ctx context.Context, code string) error {
	return s.q.InterruptAIAnswers(ctx, code)
}
