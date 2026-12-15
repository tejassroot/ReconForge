package dashboard

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSecurityHeadersAndHealthMethod(t *testing.T) {
	h := Handler()
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	for _, header := range []string{"X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy", "Content-Security-Policy"} {
		if w.Header().Get(header) == "" {
			t.Errorf("missing security header %s", header)
		}
	}

	post := httptest.NewRequest(http.MethodPost, "/api/health", nil)
	postW := httptest.NewRecorder()
	h.ServeHTTP(postW, post)
	if postW.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected POST to return 405, got %d", postW.Code)
	}
}
