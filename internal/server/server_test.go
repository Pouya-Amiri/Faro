package server

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"
)

// A server closed before it begins serving a listener closes that listener
// too, instead of serving it forever.
func TestServeListenerAfterCloseReturns(t *testing.T) {
	t.Setenv("FARO_TLS_DIR", t.TempDir())
	cfg := DefaultConfig()
	cfg.TLSDir = t.TempDir()
	server, err := New(cfg, "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	_ = server.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- server.ServeListener(context.Background(), listener) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a closed server kept serving its listener")
	}
	if again, err := net.Listen("tcp", listener.Addr().String()); err != nil {
		t.Fatalf("the listener was left open: %v", err)
	} else {
		again.Close()
	}
}
