// Package secret encrypts what the server must read back, such as the key of an
// AI service, so a copy of the database alone does not reveal it.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"

	"github.com/jackc/pgx/v5"
)

const keyInfo = "heliolytics ai v1"

// ErrUnreadable means the value was sealed with another database password, or
// was changed.
var ErrUnreadable = errors.New("secret: cannot be decrypted")

// Box seals values with AES-256-GCM. Its key comes from the database password,
// which is in .env and not in a backup.
type Box struct{ aead cipher.AEAD }

func New(databaseURL string) (*Box, error) {
	cfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	key, err := hkdf.Key(sha256.New, []byte(cfg.Password), nil, keyInfo, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts plain. The random nonce is the start of the result.
func (b *Box) Seal(plain []byte) []byte { return b.aead.Seal(nil, nil, plain, nil) }

func (b *Box) Open(sealed []byte) ([]byte, error) {
	plain, err := b.aead.Open(nil, nil, sealed, nil)
	if err != nil {
		return nil, ErrUnreadable
	}
	return plain, nil
}
