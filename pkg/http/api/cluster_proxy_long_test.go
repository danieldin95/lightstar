package api

import (
	"net/http"
	"testing"
)

func TestProxyLongWrite(t *testing.T) {
	cases := []struct {
		method string
		target string
		want   bool
	}{
		{http.MethodPost, "/api/v1/image/upload", true},
		{http.MethodPost, "/api/v1/image", true},
		{http.MethodPost, "/api/v1/image/download", true},
		{http.MethodPost, "/api/v1/instance/g-1/export", true},
		{http.MethodPost, "/api/v1/template", false},
		{http.MethodPost, "/api/v1/secret", false},
		{http.MethodGet, "/api/v1/image/upload", false},
	}
	for _, c := range cases {
		if got := proxyLongWrite(c.method, c.target); got != c.want {
			t.Fatalf("%s %s = %v, want %v", c.method, c.target, got, c.want)
		}
	}
}
