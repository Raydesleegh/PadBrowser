package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			http.Redirect(w, r, "/final", 302)
		case "/final":
			if r.Header.Get("Cookie") != "" && r.Referer() != "" {
				t.Error("cookie forwarded")
			}
			w.Write([]byte("hello"))
		case "/big":
			w.Header().Set("Content-Length", "600000000")
			w.WriteHeader(200)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	p := &progress{}
	path := filepath.Join(dir, "file")
	get := func(suffix string) error {
		return download(context.Background(), srv.Client().Transport, srv.URL+suffix, "a=b", path, p)
	}
	for _, s := range []string{"/big", "/missing"} {
		if get(s) == nil {
			t.Fatal("bad file accepted")
		}
	}
	if err := get("/start"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "hello" || p.received.Load() != 5 {
		t.Fatal("invalid download")
	}
	if get("/final") == nil {
		t.Fatal("overwrote existing file")
	}
}
