package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPasswordHashRoundTrip(t *testing.T) {
	const password = "correct horse battery"
	hash := HashPassword(password)
	if strings.Contains(hash, password) || hash == HashPassword(password) {
		t.Fatalf("hash is not salted or holds the password: %q", hash)
	}
	if ok, err := CheckPassword(hash, password); err != nil || !ok {
		t.Fatalf("right password: ok=%v err=%v", ok, err)
	}
	if ok, err := CheckPassword(hash, password+" "); err != nil || ok {
		t.Fatalf("wrong password: ok=%v err=%v", ok, err)
	}
}

func TestCheckPasswordRejectsDamagedHash(t *testing.T) {
	for _, hash := range []string{
		"", "plain", "$argon2id$v=19$m=19456,t=2,p=1$", "$argon2id$v=19$m=19456,t=2,p=1$c2FsdA",
		"$argon2id$v=18$m=19456,t=2,p=1$c2FsdA$a2V5", "$argon2id$v=19$m=19456,t=0,p=1$c2FsdA$a2V5",
	} {
		if ok, err := CheckPassword(hash, "anything at all"); err == nil || ok {
			t.Fatalf("hash %q: ok=%v err=%v", hash, ok, err)
		}
	}
}

func TestValidatePassword(t *testing.T) {
	for password, valid := range map[string]bool{
		"":             false,
		"elevenchars":  false,
		"twelve chars": true,
		"पासवर्डपासवर्ड":          true,
		strings.Repeat("a", 1025): false,
		"bad\xffbad\xffbad\xff":   false,
	} {
		if err := ValidatePassword(password); (err == nil) != valid {
			t.Fatalf("%q: err=%v, want valid=%v", password, err, valid)
		}
	}
}

func TestRequestTokenAcceptsOnlyOneBearerToken(t *testing.T) {
	token, hash := NewToken()
	if len(token) != 47 || !strings.HasPrefix(token, "hlt_") {
		t.Fatalf("token = %q", token)
	}
	for name, tc := range map[string]struct {
		headers []string
		ok      bool
	}{
		"valid":            {[]string{"Bearer " + token}, true},
		"lowercase scheme": {[]string{"bearer " + token}, true},
		"missing":          {nil, false},
		"twice":            {[]string{"Bearer " + token, "Bearer " + token}, false},
		"no scheme":        {[]string{token}, false},
		"basic":            {[]string{"Basic " + token}, false},
		"no prefix":        {[]string{"Bearer " + token[4:]}, false},
		"short":            {[]string{"Bearer " + token[:46]}, false},
		"long":             {[]string{"Bearer " + token + "a"}, false},
	} {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		for _, value := range tc.headers {
			request.Header.Add("Authorization", value)
		}
		got, ok := RequestToken(request)
		if ok != tc.ok || ok && got != hash {
			t.Fatalf("%s: ok=%v", name, ok)
		}
	}
}
