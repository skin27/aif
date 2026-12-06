package workbench

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/runtimetest"
)

func TestRemote(t *testing.T) {
	fake := runtimetest.NewMCP(testToken, fixtures)
	srv := httptest.NewServer(fake)
	defer srv.Close()
	w, err := NewRemote(srv.URL+"/mcp", testToken, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := w.WaitReady(ctx, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if v, err := w.Validate(ctx, ordersSource(t)); err != nil || !v.Valid {
		t.Errorf("validate: %+v, %v", v, err)
	}

	// The wrong token: never ready, and why.
	wrong, err := NewRemote(srv.URL+"/mcp", strings.Repeat("x", 32), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer wrong.Close()
	short, cancelShort := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancelShort()
	if err := wrong.WaitReady(short, 10*time.Millisecond); err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a wrong token: %v", err)
	}
	if _, err := NewRemote("", testToken, 0); err == nil {
		t.Error("a remote workbench without a URL")
	}
	if _, err := NewRemote(srv.URL, "", 0); err == nil {
		t.Error("a remote workbench without a token")
	}
}
