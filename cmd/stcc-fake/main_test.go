package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
)

func do(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestDevResetRoute(t *testing.T) {
	srv := fakest.NewUnstarted()
	h := devHandler(srv)

	if rec := do(t, h, http.MethodPost, "/_reset?date=2027-01-03"); rec.Code != http.StatusNoContent {
		t.Fatalf("reset: got %d, want 204", rec.Code)
	}
	body, _ := io.ReadAll(do(t, h, http.MethodGet, "/").Body)
	if !strings.Contains(string(body), "2027-01-03") {
		t.Fatalf("status after reset lacks the new reset date: %s", body)
	}
	for _, target := range []string{"/_reset", "/_reset?date=", "/_reset?date=soon", "/_reset?date=2027-13-45"} {
		if rec := do(t, h, http.MethodPost, target); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d, want 400", target, rec.Code)
		}
	}
}

func TestDevRevokeRoute(t *testing.T) {
	srv := fakest.NewUnstarted()
	h := devHandler(srv)

	rec := do(t, h, http.MethodPost, "/_revoke?agent=BADGER")
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke: got %d, want 200", rec.Code)
	}
	if strings.TrimSpace(rec.Body.String()) == "" {
		t.Fatal("revoke returned no token")
	}
	if rec := do(t, h, http.MethodPost, "/_revoke"); rec.Code != http.StatusBadRequest {
		t.Errorf("revoke without agent: got %d, want 400", rec.Code)
	}
}
