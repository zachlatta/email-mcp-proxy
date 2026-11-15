package proxy

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"sync"
	"time"
)

type Account struct {
	ID, Blob string
	Approval bool
}
type Grant struct {
	Account, Client, Redirect, Challenge, Kind string
	Expires                                    time.Time
}
type Client struct {
	Redirects []string `json:"redirect_uris"`
	Name      string   `json:"client_name"`
}
type Proposal struct {
	ID, Account, Blob, Status, Detail string
	Expires                           time.Time
}
type State struct {
	Accounts  map[string]Account
	Grants    map[string]Grant
	Clients   map[string]Client
	Proposals map[string]Proposal
}

func emptyState() State {
	return State{map[string]Account{}, map[string]Grant{}, map[string]Client{}, map[string]Proposal{}}
}

// Store serializes short state transitions. No network mail calls may run inside Update.
type Store interface {
	Update(context.Context, func(*State) error) error
}
type Memory struct {
	mu    sync.Mutex
	state State
}

func NewMemory() *Memory { return &Memory{state: emptyState()} }
func (m *Memory) Update(_ context.Context, f func(*State) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, _ := json.Marshal(m.state)
	var copy State
	_ = json.Unmarshal(b, &copy)
	if e := f(&copy); e != nil {
		return e
	}
	m.state = copy
	return nil
}

type Postgres struct{ Pool *pgxpool.Pool }

func NewPostgres(ctx context.Context, url string) (*Postgres, error) {
	p, e := pgxpool.New(ctx, url)
	if e != nil {
		return nil, e
	}
	if e = p.Ping(ctx); e != nil {
		p.Close()
		return nil, e
	}
	return &Postgres{p}, nil
}
func (p *Postgres) Update(ctx context.Context, f func(*State) error) error {
	tx, e := p.Pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	var b []byte
	if e = tx.QueryRow(ctx, "SELECT state FROM proxy_state WHERE id=1 FOR UPDATE").Scan(&b); e != nil {
		return e
	}
	s := emptyState()
	if e = json.Unmarshal(b, &s); e != nil {
		return e
	}
	if e = f(&s); e != nil {
		return e
	}
	b, e = json.Marshal(s)
	if e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, "UPDATE proxy_state SET state=$1 WHERE id=1", b); e != nil {
		return e
	}
	return tx.Commit(ctx)
}
