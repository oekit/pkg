package urlguard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientBlocksRedirectToMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer srv.Close()
	g, err := New(WithAllowCIDRs("127.0.0.0/8"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := Client(g, 3*time.Second).Get(srv.URL)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil {
		t.Fatal("redirect to metadata endpoint must be rejected")
	}
}

func TestClientFollowsAllowedRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/final" {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.Redirect(w, r, "/final", http.StatusFound)
	}))
	defer srv.Close()
	g, err := New(WithAllowCIDRs("127.0.0.0/8"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := Client(g, 3*time.Second).Get(srv.URL)
	if err != nil {
		t.Fatalf("allowed redirect rejected: %v", err)
	}
	resp.Body.Close()
}

func TestTransportAppliesDialGuard(t *testing.T) {
	g, err := New(WithAllowCIDRs("10.0.0.0/8"))
	if err != nil {
		t.Fatal(err)
	}
	if err := Check(g, "http://127.0.0.1:1/x"); err == nil {
		t.Fatal("loopback literal must be blocked by Check")
	}
	dial := Transport(g)
	_ = context.Background()
	if tr, ok := dial.(*http.Transport); !ok || tr.DialContext == nil {
		t.Fatal("Transport did not install a guarded dialer")
	}
}
