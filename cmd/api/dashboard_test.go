package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"schemasync/internal/model"
	"schemasync/internal/store/postgres"
)

func TestDashboardPermissions(t *testing.T) {
	viewer := strings.Repeat("v", 32)
	operator := strings.Repeat("o", 32)
	approver := strings.Repeat("a", 32)
	accounts, err := parseUsers(fmt.Sprintf(`[{"role":"viewer","name":"Viewer","sha256":"%x"},{"role":"operator","name":"Operator","sha256":"%x","database_url":"private-operator"},{"role":"approver","name":"Reviewer","sha256":"%x","database_url":"private-reviewer"}]`, sha256.Sum256([]byte(viewer)), sha256.Sum256([]byte(operator)), sha256.Sum256([]byte(approver))), [32]byte{})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	var used string
	dashboard(mux, accounts, func(ctx context.Context, id string, min time.Duration, before int64) (postgres.Snapshot, error) {
		return postgres.Snapshot{}, nil
	}, func(ctx context.Context, dsn, id, name string, status model.ConsumerStatus) error {
		used = dsn
		return nil
	}, time.Hour)
	for _, tc := range []struct {
		key, status string
		want        int
		dsn         string
	}{
		{"", "", 401, ""}, {viewer, "", 200, ""}, {viewer, "migrated", 403, ""}, {viewer, "exempt", 403, ""}, {operator, "waived", 403, ""}, {operator, "migrated", 204, "private-operator"}, {approver, "migrated", 403, ""}, {approver, "exempt", 204, "private-reviewer"}, {approver, "waived", 204, "private-reviewer"}, {approver, "invalid", 400, ""}, {operator, `migrated","actor":"spoof`, 400, ""},
	} {
		used = ""
		req := httptest.NewRequest("GET", "/dashboard/data", nil)
		if tc.status != "" {
			req = httptest.NewRequest("POST", "/dashboard/status", strings.NewReader(`{"change":"c","consumer":"s","status":"`+tc.status+`"}`))
		}
		req.Header.Set("Authorization", "Bearer "+tc.key)
		w := httptest.NewRecorder()
		headers(mux).ServeHTTP(w, req)
		if w.Code != tc.want || used != tc.dsn || strings.Contains(w.Body.String(), "private-") || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("status %q: HTTP %d, used %q", tc.status, w.Code, used)
		}
	}
}

func TestBadConfiguration(t *testing.T) {
	hash := sha256.Sum256([]byte("example"))
	user := fmt.Sprintf(`{"name":"Jane","role":"viewer","sha256":"%x"}`, hash)
	for _, raw := range []string{"", "[]", "[" + user + "," + user + "]", strings.Replace("["+user+"]", "viewer", "approver", 1)} {
		if _, err := parseUsers(raw, [32]byte{}); err == nil {
			t.Fatal("accepted invalid configuration")
		}
	}
	if _, err := parseUsers("["+user+"]", hash); err == nil {
		t.Fatal("reused gate key")
	}
}
