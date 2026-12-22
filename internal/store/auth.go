package store

import (
	"context"
	"errors"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
)

// ServerLogin is what a login checks and returns. PasswordHash is empty until
// the owner sets a password.
type ServerLogin struct {
	ServerID     string
	PasswordHash string
}

func (s *Store) ServerLogin(ctx context.Context) (ServerLogin, error) {
	row, err := s.q.ReadServerLogin(ctx)
	if err != nil {
		return ServerLogin{}, err
	}
	return ServerLogin{ServerID: row.ServerID.String(), PasswordHash: row.PasswordHash.String}, nil
}

// SetPassword stores a new password hash and signs out every device.
func (s *Store) SetPassword(ctx context.Context, hash string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.SetPasswordHash(ctx, hash); err != nil {
			return err
		}
		return q.DeleteAllDevices(ctx)
	})
}

func (s *Store) AddDevice(ctx context.Context, name string, client auth.Client, token auth.TokenHash) error {
	return s.q.InsertDevice(ctx, db.InsertDeviceParams{Name: name, Client: string(client), TokenHash: token[:]})
}

// FindDevice returns the device a token was issued to, or false when the token
// is unknown or was revoked.
func (s *Store) FindDevice(ctx context.Context, token auth.TokenHash) (auth.Device, bool, error) {
	row, err := s.q.FindDevice(ctx, token[:])
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.Device{}, false, nil
	}
	if err != nil {
		return auth.Device{}, false, err
	}
	if row.Stale {
		if err := s.q.TouchDevice(ctx, row.ID); err != nil {
			return auth.Device{}, false, err
		}
	}
	return auth.Device{ID: row.ID, Client: auth.Client(row.Client)}, true, nil
}

// RemoveDevice signs a device out. It returns false when there is no such device.
func (s *Store) RemoveDevice(ctx context.Context, id int64) (bool, error) {
	removed, err := s.q.DeleteDevice(ctx, id)
	return removed > 0, err
}

type DeviceInfo struct {
	ID         int64
	Name       string
	Client     string
	CreatedAt  time.Time
	LastSeenAt time.Time
}

func (s *Store) Devices(ctx context.Context) ([]DeviceInfo, error) {
	rows, err := s.q.ListDevices(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]DeviceInfo, len(rows))
	for i, row := range rows {
		out[i] = DeviceInfo{ID: row.ID, Name: row.Name, Client: row.Client,
			CreatedAt: row.CreatedAt.Time, LastSeenAt: row.LastSeenAt.Time}
	}
	return out, nil
}
