package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestEncryptedTransfer(t *testing.T) {
	var object []byte
	var mu sync.Mutex
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == "PUT" {
			if r.Header.Get("If-None-Match") != "*" || object != nil {
				w.WriteHeader(412)
				return
			}
			object, _ = io.ReadAll(r.Body)
			return
		}
		w.Write(object)
	}))
	defer server.Close()
	dir := t.TempDir()
	plain := bytes.Repeat([]byte("registry data"), 200000)
	if dump := os.Getenv("SS_DRILL_DUMP"); dump != "" {
		var err error
		plain, err = os.ReadFile(dump)
		if err != nil {
			t.Fatal(err)
		}
	}
	src, dst := filepath.Join(dir, "source"), filepath.Join(dir, "restored")
	if err := os.WriteFile(src, plain, 0600); err != nil {
		t.Fatal(err)
	}
	key := bytes.Repeat([]byte{1}, 32)
	run := func(mode, path string, expected []byte) ([]byte, error) {
		return transfer(t.Context(), server.Client(), mode, path, server.URL, key, expected)
	}
	sum, err := run("push", src, nil)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	contains := bytes.Contains(object, plain[:32])
	mu.Unlock()
	if contains {
		t.Fatal("plaintext")
	}
	if _, err = run("push", src, nil); err == nil {
		t.Fatal("overwrite")
	}
	if _, err = run("pull", dst, sum); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatal("restore differs")
	}
	if dump := os.Getenv("SS_DRILL_DUMP"); dump != "" {
		f, err := os.OpenFile(dump+".verified", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write(got); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	bad := dst + ".bad"
	reject := func(digest []byte) {
		if _, err := run("pull", bad, digest); err == nil {
			t.Fatal("corruption accepted")
		}
		if _, err := os.Stat(bad); !os.IsNotExist(err) {
			t.Fatal("partial output")
		}
	}
	reject(make([]byte, 32))
	key[0]++
	reject(sum)
	key[0]--
	mu.Lock()
	object[40] ^= 1
	mu.Unlock()
	reject(sum)
	mu.Lock()
	object[40] ^= 1
	object = object[:len(object)-1]
	mu.Unlock()
	reject(sum)
}
