package httpapi

import (
	"context"
	"crypto/sha256"
	"net/http"
	"strings"
	"time"
)

type recorder func(context.Context, [32]byte, string, bool) (bool, error)

// Ingest serves authenticated source signals.
func Ingest(record recorder) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	slots := make(chan struct{}, 32)
	mux.HandleFunc("POST /v1/{kind}/{action}", func(w http.ResponseWriter, r *http.Request) {
		kind, action := r.PathValue("kind"), r.PathValue("action")
		if (kind != "api" && kind != "event") || (action != "access" && action != "heartbeat") {
			w.WriteHeader(404)
			return
		}
		if r.ContentLength != 0 || len(r.TransferEncoding) > 0 || r.URL.RawQuery != "" {
			w.WriteHeader(400)
			return
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || len(token) < 32 || len(r.Header.Values("Authorization")) != 1 {
			w.WriteHeader(401)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.WriteHeader(503)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		ok, err := record(ctx, sha256.Sum256([]byte(token)), kind, action == "access")
		if err != nil {
			w.WriteHeader(503)
			return
		}
		if !ok {
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(204)
	})
	return mux
}
