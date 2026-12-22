package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Argon2id settings from the OWASP password storage guidance.
const (
	argonMemoryKiB = 19 * 1024
	argonTime      = 2
	argonThreads   = 1
	argonSaltLen   = 16
	argonKeyLen    = 32
)

const (
	MinPasswordLength = 12
	maxPasswordBytes  = 1024
)

var ErrPasswordLength = fmt.Errorf("the password must have at least %d characters", MinPasswordLength)

func ValidatePassword(password string) error {
	if len(password) > maxPasswordBytes || !utf8.ValidString(password) {
		return errors.New("the password is too long or not valid text")
	}
	if utf8.RuneCountInString(password) < MinPasswordLength {
		return ErrPasswordLength
	}
	return nil
}

// HashPassword returns an Argon2id hash in the standard PHC text form.
func HashPassword(password string) string {
	salt := make([]byte, argonSaltLen)
	_, _ = rand.Read(salt) // crypto/rand.Read never returns an error
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version,
		argonMemoryKiB, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

// CheckPassword reports whether password matches a hash from HashPassword.
func CheckPassword(hash, password string) (bool, error) {
	var version int
	var memory, time uint32
	var threads uint8
	var encoded string
	if _, err := fmt.Sscanf(hash, "$argon2id$v=%d$m=%d,t=%d,p=%d$%s",
		&version, &memory, &time, &threads, &encoded); err != nil || version != argon2.Version {
		return false, errors.New("auth: stored password hash is not valid")
	}
	saltText, keyText, _ := strings.Cut(encoded, "$")
	salt, saltErr := base64.RawStdEncoding.DecodeString(saltText)
	want, keyErr := base64.RawStdEncoding.DecodeString(keyText)
	if saltErr != nil || keyErr != nil || len(salt) == 0 || len(want) == 0 || time == 0 || threads == 0 {
		return false, errors.New("auth: stored password hash is not valid")
	}
	got := argon2.IDKey([]byte(password), salt, time, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
