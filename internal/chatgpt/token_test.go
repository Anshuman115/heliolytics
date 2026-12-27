package chatgpt

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/ai/provider"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const untilRefresh = time.Hour - refreshBefore + time.Second

func TestParallelCallsMakeOneRefreshAndStoreTheRotation(t *testing.T) {
	s := newSetup(t)
	s.signIn(t)
	s.clock.add(untilRefresh)
	var calls sync.WaitGroup
	for range 20 {
		calls.Go(func() {
			if token, err := s.Token(t.Context()); err != nil || token != "access-2" {
				t.Errorf("Token = %q, %v", token, err)
			}
		})
	}
	calls.Wait()
	if s.openAI.refreshes != 1 {
		t.Fatalf("refreshes = %d, want 1", s.openAI.refreshes)
	}
	// The fake refuses a used refresh token, so this passes only with the new one.
	s.clock.add(untilRefresh)
	s.wantToken(t, "access-3")
}

func TestRefusedRefreshAsksForANewSignIn(t *testing.T) {
	s := newSetup(t)
	s.signIn(t)
	s.clock.add(untilRefresh)
	s.openAI.refuse = "invalid_grant"
	_, err := s.Token(t.Context())
	wantCode(t, err, ai.CodeSignInNeeded)
	signedIn, needsSignIn, email, err := s.Status(t.Context())
	if err != nil || signedIn || !needsSignIn || email != testEmail {
		t.Fatalf("Status = %v, %v, %q, %v", signedIn, needsSignIn, email, err)
	}

	s.openAI.refuse = ""
	_, err = s.Token(t.Context())
	wantCode(t, err, ai.CodeSignInNeeded)
	if s.openAI.refreshes != 0 {
		t.Fatal("a refused refresh token was sent again")
	}
	if page := s.signIn(t); page.Get("client_id") != issuedClient {
		t.Fatalf("client_id = %q", page.Get("client_id"))
	}
	if signedIn, needsSignIn, _, _ := s.Status(t.Context()); !signedIn || needsSignIn {
		t.Fatalf("Status = %v, %v", signedIn, needsSignIn)
	}
}

func TestFailedRefreshKeepsTheSignIn(t *testing.T) {
	s := newSetup(t)
	s.signIn(t)
	s.clock.add(untilRefresh)
	before := s.row(t)

	issuer := s.Issuer
	s.Issuer = "http://127.0.0.1:1"
	_, err := s.Token(t.Context())
	wantCode(t, err, ai.CodeUnreachable)
	s.Issuer = issuer
	s.openAI.status = 503
	_, err = s.Token(t.Context())
	wantCode(t, err, ai.CodeFailed)

	if after := s.row(t); !reflect.DeepEqual(after, before) {
		t.Fatalf("stored sign-in changed: %+v", after)
	}
	s.openAI.status = 0
	s.wantToken(t, "access-2")
}

func TestSentRefreshIsStoredWhenTheCallerLeaves(t *testing.T) {
	s := newSetup(t)
	s.signIn(t)
	s.clock.add(untilRefresh)
	s.openAI.entered, s.openAI.hold = make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = s.Token(ctx)
	}()
	<-s.openAI.entered
	cancel()
	close(s.openAI.hold)
	<-done
	s.openAI.entered = nil
	s.wantToken(t, "access-2")
	if s.openAI.refreshes != 1 {
		t.Fatalf("refreshes = %d, want 1", s.openAI.refreshes)
	}
}

func TestSignOutDuringARefreshStaysSignedOut(t *testing.T) {
	s := newSetup(t)
	s.signIn(t)
	s.clock.add(untilRefresh)
	s.openAI.entered, s.openAI.hold = make(chan struct{}), make(chan struct{})
	var calls sync.WaitGroup
	calls.Go(func() { _, _ = s.Token(t.Context()) })
	<-s.openAI.entered
	calls.Go(func() {
		if err := s.SignOut(t.Context()); err != nil {
			t.Error(err)
		}
	})
	close(s.openAI.hold)
	calls.Wait()
	if row := s.row(t); row.Secret != nil {
		t.Fatal("the refresh brought the sign-in back")
	}
	if len(s.openAI.revoked) != 1 || s.openAI.revoked[0].Get("token") != "refresh-2" {
		t.Fatalf("revoked = %v, want the newest token", s.openAI.revoked)
	}
}

func TestSignOutKeepsOnlyTheHostID(t *testing.T) {
	s := newSetup(t)
	first := s.signIn(t)
	pending := s.start(t)
	callback := s.openAI.approve(t, pending.AuthorizeURL)
	if err := s.SignOut(t.Context()); err != nil {
		t.Fatal(err)
	}
	host := store.ChatGPT{HostID: first.Get("ext_agent_host_id")}
	if row := s.row(t); !reflect.DeepEqual(row, host) {
		t.Fatalf("stored = %+v", row)
	}
	revoked := s.openAI.revoked[0]
	if revoked.Get("token") != "refresh-1" || revoked.Get("client_id") != issuedClient {
		t.Fatalf("revoked = %v", revoked)
	}
	_, err := s.Token(t.Context())
	wantCode(t, err, ai.CodeSignInNeeded)
	_, err = s.Finish(t.Context(), pending.ID, callback.Encode())
	wantCode(t, err, ai.CodeSignInNeeded)

	again := s.signIn(t)
	if again.Get("client_id") != registerClientID || again.Get("ext_agent_host_id") != host.HostID {
		t.Fatalf("sign-in after sign-out = %v", again)
	}
	s.openAI.noRevoke = true
	if err := s.SignOut(t.Context()); err != nil {
		t.Fatal(err)
	}
	if row := s.row(t); !reflect.DeepEqual(row, host) {
		t.Fatalf("stored after an unconfirmed sign-out = %+v", row)
	}
}

func TestRestoredSignInThatCannotBeReadNeedsANewOne(t *testing.T) {
	s := newSetup(t)
	s.signIn(t)
	s.box = newBox(t, "two")
	_, err := s.Token(t.Context())
	wantCode(t, err, ai.CodeSignInNeeded)
	if signedIn, needsSignIn, _, err := s.Status(t.Context()); err != nil || signedIn || !needsSignIn {
		t.Fatalf("Status = %v, %v, %v", signedIn, needsSignIn, err)
	}
	s.signIn(t)
	s.wantToken(t, "access-2")
}

func TestModelsKeepsListedOnesInOrder(t *testing.T) {
	s := newSetup(t)
	s.signIn(t)
	models, err := s.Models(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []provider.ModelInfo{{ID: "zeta", Name: "Zeta"}, {ID: "alpha", Name: "Alpha"}}
	if !reflect.DeepEqual(models, want) {
		t.Fatalf("models = %v, want %v", models, want)
	}
	s.openAI.issued = 9
	_, err = s.Models(t.Context())
	wantCode(t, err, ai.CodeSignInNeeded)
}
