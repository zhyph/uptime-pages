package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCheck(t *testing.T) {
	slow := make(chan struct{})
	t.Cleanup(func() { close(slow) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
		case "/err":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/slow":
			select {
			case <-slow:
			case <-r.Context().Done():
			}
		}
	}))
	t.Cleanup(srv.Close)
	client := &http.Client{Timeout: 200 * time.Millisecond}

	tests := []struct {
		path string
		up   bool
		code int
	}{
		{"/ok", true, 200},
		{"/err", false, 503},
		{"/slow", false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			r := check(client, srv.URL+tt.path)
			if r.Up != tt.up || r.Code != tt.code {
				t.Fatalf("got up=%v code=%d, want up=%v code=%d", r.Up, r.Code, tt.up, tt.code)
			}
		})
	}
}

func TestCheckAllKeepsOrder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/down" {
			w.WriteHeader(500)
		}
	}))
	t.Cleanup(srv.Close)
	urls := []string{srv.URL + "/a", srv.URL + "/down", srv.URL + "/b"}
	got := checkAll(srv.Client(), urls)
	if !got[0].Up || got[1].Up || !got[2].Up {
		t.Fatalf("results out of order: %+v", got)
	}
}

func TestUptime(t *testing.T) {
	rs := []Result{{Up: true}, {Up: false}, {Up: true}, {Up: true}}
	if got := uptime(rs); got != 75 {
		t.Fatalf("uptime = %v, want 75", got)
	}
	if got := uptime(nil); got != 0 {
		t.Fatalf("uptime(nil) = %v, want 0", got)
	}
}

func TestUpdateTrimsAndDropsRemovedSites(t *testing.T) {
	old := History{
		"a":    {{Ms: 1}, {Ms: 2}, {Ms: 3}},
		"gone": {{Ms: 9}},
	}
	h := update(old, []string{"a", "new"}, []Result{{Ms: 4}, {Ms: 5}}, 3)
	if _, ok := h["gone"]; ok {
		t.Fatal("removed site still in history")
	}
	if a := h["a"]; len(a) != 3 || a[0].Ms != 2 || a[2].Ms != 4 {
		t.Fatalf("a = %+v, want Ms 2,3,4", a)
	}
	if n := h["new"]; len(n) != 1 || n[0].Ms != 5 {
		t.Fatalf("new = %+v", n)
	}
}

func TestReadSitesSkipsCommentsAndBlanks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sites.txt")
	os.WriteFile(p, []byte("# comment\n\n https://a.example \nhttps://b.example\n"), 0o644)
	got, err := readSites(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "https://a.example,https://b.example" {
		t.Fatalf("got %q", got)
	}
}
