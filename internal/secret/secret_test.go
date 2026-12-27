package secret

import (
	"bytes"
	"errors"
	"testing"
)

func box(t *testing.T, databaseURL string) *Box {
	t.Helper()
	b, err := New(databaseURL)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return b
}

func TestSealedValueOpensAfterARestart(t *testing.T) {
	plain := []byte(`{"key":"sk-test"}`)
	sealed := box(t, "postgres://app:first@db:5432/helio").Seal(plain)
	if bytes.Contains(sealed, []byte("sk-test")) {
		t.Fatal("the sealed value holds the plain text")
	}
	// Only the password counts: the same server can move to another host.
	opened, err := box(t, "postgres://app:first@localhost:6543/other").Open(sealed)
	if err != nil || !bytes.Equal(opened, plain) {
		t.Fatalf("opened = %q, err = %v", opened, err)
	}
	if again := box(t, "postgres://app:first@db:5432/helio").Seal(plain); bytes.Equal(again, sealed) {
		t.Fatal("two seals of one value are equal")
	}
}

func TestOpenRefusesAnotherPasswordAndChangedBytes(t *testing.T) {
	b := box(t, "postgres://app:first@db/helio")
	sealed := b.Seal([]byte("value"))

	if _, err := box(t, "postgres://app:second@db/helio").Open(sealed); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("another password: %v", err)
	}
	for length := range sealed {
		if _, err := b.Open(sealed[:length]); !errors.Is(err, ErrUnreadable) {
			t.Fatalf("cut to %d bytes: %v", length, err)
		}
	}
	for i := range sealed {
		changed := bytes.Clone(sealed)
		changed[i] ^= 1
		if _, err := b.Open(changed); !errors.Is(err, ErrUnreadable) {
			t.Fatalf("byte %d changed: %v", i, err)
		}
	}
}
