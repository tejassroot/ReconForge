package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tejassroot/reconforge/internal/version"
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
	var payload map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid health JSON: %v", err)
	}
	if payload["version"] != version.Version {
		t.Fatalf("expected version %q, got %q", version.Version, payload["version"])
	}

	head := httptest.NewRequest(http.MethodHead, "/api/health", nil)
	headW := httptest.NewRecorder()
	h.ServeHTTP(headW, head)
	if headW.Code != http.StatusOK || headW.Body.Len() != 0 {
		t.Fatalf("unexpected HEAD response: code=%d len=%d", headW.Code, headW.Body.Len())
	}

	post := httptest.NewRequest(http.MethodPost, "/api/health", nil)
	postW := httptest.NewRecorder()
	h.ServeHTTP(postW, post)
	if postW.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected POST to return 405, got %d", postW.Code)
	}

	rootPost := httptest.NewRequest(http.MethodPost, "/", nil)
	rootPostW := httptest.NewRecorder()
	h.ServeHTTP(rootPostW, rootPost)
	if rootPostW.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected POST / to return 405, got %d", rootPostW.Code)
	}
}
