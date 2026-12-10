package api

import (
	"bytes"
	"context"
	"crypto/x509"
	"log"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestCrudRejectsPathChangingIDs(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	c := NewClient(Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(&bytes.Buffer{}, "", 0)})
	opts := ReqOpts{GetEndpoint: "/x/get_item", UpdateEndpoint: "/x/set_item", DeleteEndpoint: "/x/del_item", Monad: "item"}

	for _, id := range []string{"..", ".", "../../core/firmware/poweroff", `..\core`, "a/b"} {
		if _, err := Get(c, context.Background(), opts, &struct{}{}, id); err == nil {
			t.Errorf("Get(%q) succeeded", id)
		}
		if err := Update(c, context.Background(), opts, &struct{}{}, id); err == nil {
			t.Errorf("Update(%q) succeeded", id)
		}
		if err := Delete(c, context.Background(), opts, id); err == nil {
			t.Errorf("Delete(%q) succeeded", id)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("%d requests reached the server", n)
	}
}

func TestCrudEscapesIDs(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.EscapedPath()
		w.Write([]byte(`{"result":"deleted"}`))
	}))
	defer srv.Close()
	c := NewClient(Options{Uri: srv.URL, MaxRetries: 1, Logger: log.New(&bytes.Buffer{}, "", 0)})

	if err := Delete(c, context.Background(), ReqOpts{DeleteEndpoint: "/x/del_item"}, "a?b#c d"); err != nil {
		t.Fatal(err)
	}
	if want := "/api/x/del_item/a%3Fb%23c%20d"; got != want {
		t.Fatalf("path = %s, want %s", got, want)
	}
}

func TestCallRejectsDotSegments(t *testing.T) {
	c := NewClient(Options{Uri: "http://127.0.0.1:1", MaxRetries: 1, Logger: log.New(&bytes.Buffer{}, "", 0)})
	for _, p := range []string{".", ".."} {
		if _, err := Call(c, context.Background(), RPCOpts{BaseEndpoint: "/x/y", Method: "GET", PathParameters: []string{p}}, &struct{}{}); err == nil {
			t.Errorf("Call with path parameter %q succeeded", p)
		}
	}
}

func TestClientTrustsRootCAs(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{}`)) }))
	defer srv.Close()
	logger := log.New(&bytes.Buffer{}, "", 0)

	if err := NewClient(Options{Uri: srv.URL, MaxRetries: 1, Logger: logger}).doRequest(context.Background(), "GET", "/x", nil, &struct{}{}); err == nil {
		t.Fatal("untrusted certificate was accepted")
	}
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	if err := NewClient(Options{Uri: srv.URL, MaxRetries: 1, RootCAs: pool, Logger: logger}).doRequest(context.Background(), "GET", "/x", nil, &struct{}{}); err != nil {
		t.Fatalf("certificate signed by RootCAs was rejected: %v", err)
	}
}
