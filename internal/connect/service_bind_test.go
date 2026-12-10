package connect

import (
	"testing"

	"github.com/ebenderooock/loom/internal/storage"
)

func TestServiceBindsPostgresPlaceholders(t *testing.T) {
	svc := &service{engine: storage.EnginePostgres}
	query := "UPDATE connections SET name = ?, enabled = ? WHERE id = ?"
	want := "UPDATE connections SET name = $1, enabled = $2 WHERE id = $3"
	if got := svc.bind(query); got != want {
		t.Fatalf("bind() = %q, want %q", got, want)
	}
}

func TestServiceLeavesSQLitePlaceholdersUnchanged(t *testing.T) {
	svc := &service{engine: storage.EngineSQLite}
	query := "UPDATE connections SET name = ? WHERE id = ?"
	if got := svc.bind(query); got != query {
		t.Fatalf("bind() = %q, want unchanged %q", got, query)
	}
}
