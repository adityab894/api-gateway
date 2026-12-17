package main

import (
	"context"
	"crypto/sha256"
	"net/http/httptest"
	"schemasync/internal/model"
	"testing"
	"time"
)

func TestPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, query, token string
		status             int
		want               time.Duration
	}{
		{"no token", "", "", 401, 0}, {"invalid", "", "bad", 401, 0}, {"too short", "&quiet=1h", "ok", 400, 0}, {"default", "", "ok", 200, 24 * time.Hour}, {"extended", "&quiet=48h", "ok", 200, 48 * time.Hour}, {"duplicate", "&quiet=48h&quiet=1h", "ok", 400, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got time.Duration
			h := service(sha256.Sum256([]byte("ok")), 24*time.Hour, func(_ context.Context, id string, min, window time.Duration) (model.GateDecision, error) {
				if id != "test" || min != 24*time.Hour {
					t.Fatal("policy changed")
				}
				got = window
				return model.GateDecision{}, nil
			}, nil)
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "/v1/gate?change=test"+tc.query, nil)
			r.Header.Set("Authorization", "Bearer "+tc.token)
			h.ServeHTTP(w, r)
			if w.Code != tc.status || got != tc.want {
				t.Fatalf("got %d duration %v", w.Code, got)
			}
		})
	}
}
