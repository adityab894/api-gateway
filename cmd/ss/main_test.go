package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCLI(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Query().Get("change") {
		case "pass":
			w.Write([]byte(`{"change_id":"pass","pass":true,"evaluated_at":"2026-01-01T00:00:00Z","quiet_window":3600000000000}`))
		case "fail":
			w.Write([]byte(`{"change_id":"fail","pass":false,"reasons":["pending"],"evaluated_at":"2026-01-01T00:00:00Z","quiet_window":3600000000000}`))
		case "broken":
			w.Write([]byte(`{"pass":true}`))
		default:
			w.WriteHeader(503)
		}
	}))
	defer server.Close()
	t.Setenv("SCHEMASYNC_URL", server.URL)
	t.Setenv("SCHEMASYNC_TOKEN", token)
	t.Setenv("DATABASE_URL", "")
	t.Setenv("SCHEMASYNC_CONFIG", "")
	for _, tc := range []struct {
		cmd  string
		code int
	}{
		{"gate pass", 0}, {"gate fail", 1}, {"gate --warn fail", 0}, {"gate broken", 2}, {"gate unavailable", 2}, {"gate --warn unavailable", 0}, {"gate --quiet 2h pass", 2}, {"gate --warn --quiet aaa pass", 0}, {"change create", 2}, {"consumer add", 2}, {"manifest scan", 2}, {"evidence", 2}, {"help", 0}, {"gate pass --quiet 1h", 2},
	} {
		t.Run(tc.cmd, func(t *testing.T) {
			if got := run(strings.Fields(tc.cmd)); got != tc.code {
				t.Fatalf("exit %d want %d", got, tc.code)
			}
		})
	}
}
