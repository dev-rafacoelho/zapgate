package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestHandlerRefusesOtherSites(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "k" {
			w.WriteHeader(401)
		}
	}))
	defer up.Close()
	target, _ := url.Parse(up.URL)
	h := handler("127.0.0.1:8090", target, "k")
	for _, tc := range []struct {
		host, origin string
		want         int
	}{
		{"127.0.0.1:8090", "", 200},
		{"127.0.0.1:8090", "http://127.0.0.1:8090", 200},
		{"127.0.0.1:8090", "https://outro.example", 403},
		{"outro.example", "", 403},
	} {
		req := httptest.NewRequest("GET", "/instances", nil)
		req.Host = tc.host
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("%+v: %d", tc, w.Code)
		}
	}
}
