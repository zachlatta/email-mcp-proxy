package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"github.com/zachlatta/email-mcp-proxy/internal/proxy"
	"github.com/zachlatta/email-mcp-proxy/migrations"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	if e := run(); e != nil {
		log.Fatal(e)
	}
}
func run() error {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	db, e := proxy.NewPostgres(ctx, os.Getenv("DATABASE_URL"))
	if e != nil {
		return fmt.Errorf("database connection unavailable")
	}
	defer db.Pool.Close()
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		_, e = db.Pool.Exec(ctx, migrations.Initial)
		return e
	}
	base := os.Getenv("PUBLIC_URL")
	u, e := url.Parse(base)
	if e != nil || u.Host == "" || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return fmt.Errorf("PUBLIC_URL must be an HTTPS origin")
	}
	key := os.Getenv("ENVELOPE_KEY")
	b, e := base64.RawURLEncoding.DecodeString(key)
	if e != nil || len(b) != 32 {
		return fmt.Errorf("ENVELOPE_KEY must be 32 random bytes encoded as unpadded base64url")
	}
	if e = db.Update(ctx, func(*proxy.State) error { return nil }); e != nil {
		return fmt.Errorf("database schema unavailable; run migrate first")
	}
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	a := proxy.New(base, key, db, proxy.NetworkMail{})
	s := &http.Server{Addr: addr, Handler: a.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 60 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 32768}
	go func() {
		<-ctx.Done()
		stop, c := context.WithTimeout(context.Background(), 10*time.Second)
		defer c()
		_ = s.Shutdown(stop)
	}()
	log.Print("email MCP proxy listening")
	e = s.ListenAndServe()
	if e == http.ErrServerClosed {
		return nil
	}
	return e
}
