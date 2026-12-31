package admin

import (
	"strings"
	"testing"
	"time"

	"kanta/internal/catalog"
)

func newTestService(password string, now *time.Time) *Service {
	s := NewService(catalog.NewMemStore(), "", password)
	s.sleep = func(time.Duration) {}
	s.now = func() time.Time { return *now }
	return s
}

func TestSessionTokens(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := newTestService("a long enough password", &now)

	if _, ok := s.Login("wrong"); ok {
		t.Fatal("wrong password signed in")
	}
	token, ok := s.Login("a long enough password")
	if !ok || !s.Valid(token) {
		t.Fatalf("token %q from a good sign-in isn't valid", token)
	}

	exp, sig, _ := strings.Cut(token, ".")
	tests := map[string]string{
		"empty":          "",
		"no signature":   exp,
		"later expiry":   "9999999999." + sig,
		"bad signature":  exp + ".AAAA",
		"garbage":        "x.y.z",
		"other password": mustLogin(t, newTestService("another password!!", &now), "another password!!"),
	}
	for name, tok := range tests {
		if s.Valid(tok) {
			t.Errorf("%s: token %q accepted", name, tok)
		}
	}

	now = now.Add(SessionTTL + time.Second)
	if s.Valid(token) {
		t.Error("token still valid after it expired")
	}
}

func TestWrongPasswordsWait(t *testing.T) {
	now := time.Now()
	s := newTestService("a long enough password", &now)
	var waited time.Duration
	s.sleep = func(d time.Duration) { waited += d }
	s.Login("nope")
	s.Login("a long enough password")
	if waited != failDelay {
		t.Errorf("waited %v, want %v for one wrong password", waited, failDelay)
	}
}

func mustLogin(t *testing.T, s *Service, pw string) string {
	t.Helper()
	tok, ok := s.Login(pw)
	if !ok {
		t.Fatal("sign-in failed")
	}
	return tok
}
