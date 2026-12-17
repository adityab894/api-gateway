package main

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"schemasync/telemetry"
)

func TestSignal(t *testing.T) {
	token := strings.Repeat("a", 32)
	want := sha256.Sum256([]byte(token))
	srv := httptest.NewServer(ingest(func(ctx context.Context, d [32]byte, k string, hit bool) (bool, error) { return d == want, nil }))
	defer srv.Close()
	for _, tc := range []struct {
		kind string
		good bool
	}{{"api", true}, {"event", true}, {"event", false}, {"api", false}} {
		secret := token
		if !tc.good {
			secret = strings.Repeat("b", 32)
		}
		c, err := telemetry.New(srv.URL, tc.kind, secret)
		if err != nil {
			t.Fatal(err)
		}
		if (c.Heartbeat(t.Context()) == nil) != tc.good {
			t.Fatal("heartbeat")
		}
		ran := false
		if tc.kind == "api" {
			w := httptest.NewRecorder()
			c.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { ran = true })).ServeHTTP(w, httptest.NewRequest("GET", "/legacy", nil))
			if (w.Code == 200) != tc.good {
				t.Fatal(w.Code)
			}
		} else {
			err = c.Event(t.Context(), func(context.Context) error { ran = true; return nil })
			if (err == nil) != tc.good {
				t.Fatal("event result")
			}
		}
		if ran != tc.good {
			t.Fatal("unexpected processing")
		}
	}
	for _, tc := range []struct {
		path, body string
		status     int
	}{{"/v1/api/access", "private", 400}, {"/v1/api/access?q=private", "", 400}, {"/v1/event/bad", "", 404}, {"/v1/api/access", "", 401}} {
		r, err := http.Post(srv.URL+tc.path, "text/plain", strings.NewReader(tc.body))
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != tc.status {
			t.Fatal(r.StatusCode)
		}
	}
}
