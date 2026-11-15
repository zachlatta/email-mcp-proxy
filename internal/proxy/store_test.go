package proxy

import (
	"context"
	"github.com/zachlatta/email-mcp-proxy/migrations"
	"os"
	"testing"
)

func TestPostgresIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL unset; use a dedicated disposable Postgres database (see docs/deploy.md)")
	}
	p, e := NewPostgres(context.Background(), dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Pool.Close()
	if _, e = p.Pool.Exec(t.Context(), migrations.Initial); e != nil {
		t.Fatal(e)
	}
	id := random()
	if e = p.Update(t.Context(), func(s *State) error { s.Accounts[id] = Account{ID: id, Approval: true}; return nil }); e != nil {
		t.Fatal(e)
	}
	if e = p.Update(t.Context(), func(s *State) error {
		if !s.Accounts[id].Approval {
			t.Error("state lost")
		}
		delete(s.Accounts, id)
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
