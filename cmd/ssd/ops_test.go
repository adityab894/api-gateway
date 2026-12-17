package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"schemasync/internal/model"
	"strings"
	"testing"
	"time"
)

func TestOperations(t *testing.T) {
	for _, down := range []bool{true, false} {
		h := service(sha256.Sum256([]byte("key")), time.Hour, func(context.Context, string, time.Duration, time.Duration) (model.GateDecision, error) {
			return model.GateDecision{Pass: true}, nil
		}, func(context.Context) (int64, error) {
			if down {
				return 0, fmt.Errorf("offline")
			}
			return 3, nil
		})
		get := func(path, token string) *httptest.ResponseRecorder {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", path, nil)
			r.Header.Set("Authorization", "Bearer "+token)
			h.ServeHTTP(w, r)
			return w
		}
		if get("/metrics", "wrong").Code != 401 {
			t.Fatal("unauthenticated metrics")
		}
		if (get("/readyz", "").Code == 503) != down {
			t.Fatal("readiness")
		}
		get("/v1/gate?change=a", "key")
		body := get("/metrics", "key").Body.String()
		if !strings.Contains(body, `schemasync_gate_total{result="pass"} 1`) || strings.Contains(body, "schemasync_database_up 0") != down {
			t.Fatal(body)
		}
	}
}
