package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"schemasync/internal/model"
	"schemasync/internal/store"
	"schemasync/internal/store/postgres"
)

//go:embed web/*
var files embed.FS

type account struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	Hash   string `json:"sha256"`
	URL    string `json:"database_url"`
	digest [32]byte
}

func parseUsers(raw string, gate [32]byte) ([]account, error) {
	var accounts []account
	invalid := errors.New("invalid accounts")
	if json.Unmarshal([]byte(raw), &accounts) != nil || len(accounts) == 0 {
		return nil, invalid
	}
	seen := map[[32]byte]bool{gate: true}
	names := map[string]bool{}
	for i := range accounts {
		a := &accounts[i]
		b, err := hex.DecodeString(a.Hash)
		if err != nil || len(b) != 32 || strings.TrimSpace(a.Name) == "" || names[a.Name] {
			return nil, invalid
		}
		names[a.Name] = true
		copy(a.digest[:], b)
		if seen[a.digest] {
			return nil, invalid
		}
		seen[a.digest] = true
		switch a.Role {
		case "viewer":
			if a.URL != "" {
				return nil, invalid
			}
		case "operator", "approver":
			if a.URL == "" {
				return nil, invalid
			}
		default:
			return nil, invalid
		}
	}
	return accounts, nil
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "private, no-store")
		next.ServeHTTP(w, r)
	})
}

type snapshotFunc func(context.Context, string, time.Duration, int64) (postgres.Snapshot, error)
type updateFunc func(context.Context, string, string, string, model.ConsumerStatus) error

func dashboard(mux *http.ServeMux, users []account, load snapshotFunc, update updateFunc, min time.Duration) {
	for path, file := range map[string]string{"/{$}": "index.html", "/app.js": "app.js", "/style.css": "style.css"} {
		data, err := files.ReadFile("web/" + file)
		if err != nil {
			panic(err)
		}
		mime := map[string]string{"index.html": "text/html", "app.js": "text/javascript", "style.css": "text/css"}[file]
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", mime+"; charset=utf-8")
			_, _ = w.Write(data)
		})
	}
	slots := make(chan struct{}, 12)
	secure := func(fn func(http.ResponseWriter, *http.Request, account)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			hash := sha256.Sum256([]byte(raw))
			var user account
			for _, a := range users {
				if subtle.ConstantTimeCompare(hash[:], a.digest[:]) == 1 {
					user = a
				}
			}
			if !ok || len(raw) < 32 || len(r.Header.Values("Authorization")) != 1 || user.Name == "" {
				http.Error(w, "Invalid access key", 401)
				return
			}
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				http.Error(w, "Busy", 503)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
			defer cancel()
			fn(w, r.WithContext(ctx), user)
		}
	}
	mux.HandleFunc("GET /dashboard/data", secure(func(w http.ResponseWriter, r *http.Request, a account) {
		q := r.URL.Query()
		var before int64
		if q.Has("before") {
			n, err := strconv.ParseInt(q.Get("before"), 10, 64)
			if err != nil || n <= 0 {
				http.Error(w, "Invalid cursor", 400)
				return
			}
			before = n
		}
		v, err := load(r.Context(), q.Get("change"), min, before)
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Unknown change", 404)
			return
		}
		if err != nil {
			http.Error(w, "Registry unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(struct {
			postgres.Snapshot
			Name string `json:"name"`
			Role string `json:"role"`
		}{v, a.Name, a.Role})
	}))
	mux.HandleFunc("POST /dashboard/status", secure(func(w http.ResponseWriter, r *http.Request, a account) {
		var body struct {
			Change   string               `json:"change"`
			Consumer string               `json:"consumer"`
			Status   model.ConsumerStatus `json:"status"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || body.Change == "" || body.Consumer == "" || !body.Status.IsValid() {
			http.Error(w, "Invalid status request", 400)
			return
		}
		if a.Role == "viewer" || (a.Role == "approver") != body.Status.RequiresApprover() {
			http.Error(w, "Permission denied", 403)
			return
		}
		err := update(r.Context(), a.URL, body.Change, body.Consumer, body.Status)
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "42501" {
			http.Error(w, "Database permission denied", 403)
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Consumer missing", 404)
			return
		}
		if err != nil {
			http.Error(w, "Update failed", 503)
			return
		}
		w.WriteHeader(204)
	}))
}
