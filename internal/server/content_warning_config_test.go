package server

import (
	"context"
	"testing"

	"github.com/ebenderooock/loom/internal/connect"
)

func TestEffectiveWarningKeyUsesEnabledConnectionBeforeEnvironment(t *testing.T) {
	s := newTestServer(t)
	s.connectSvc = connect.NewService(s.db.DB(), s.db.Engine())

	connection := &connect.Connection{
		Name:     "Community warnings",
		Provider: connect.ProviderDoesTheDogDie,
		Enabled:  true,
		Settings: connect.ProviderSettings{APIKey: " connection-key "},
	}
	if err := s.connectSvc.CreateConnection(context.Background(), connection); err != nil {
		t.Fatal(err)
	}

	key, err := s.effectiveWarningKey(context.Background(), "environment-key")
	if err != nil {
		t.Fatal(err)
	}
	if key != "connection-key" {
		t.Fatalf("effective key = %q, want connection key", key)
	}
}

func TestEffectiveWarningKeyIgnoresDisabledConnection(t *testing.T) {
	s := newTestServer(t)
	s.connectSvc = connect.NewService(s.db.DB(), s.db.Engine())

	if err := s.connectSvc.CreateConnection(context.Background(), &connect.Connection{
		Name:     "Community warnings",
		Provider: connect.ProviderDoesTheDogDie,
		Enabled:  false,
		Settings: connect.ProviderSettings{APIKey: "connection-key"},
	}); err != nil {
		t.Fatal(err)
	}

	key, err := s.effectiveWarningKey(context.Background(), "environment-key")
	if err != nil {
		t.Fatal(err)
	}
	if key != "environment-key" {
		t.Fatalf("effective key = %q, want environment fallback", key)
	}
}
