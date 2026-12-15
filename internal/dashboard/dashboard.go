package dashboard

import (
	"encoding/json"
	"net/http"
)

func Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "name": "ReconForge", "version": "0.1.0"})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>ReconForge</title><style>
body{font:16px system-ui;background:#10141c;color:#e8edf5;margin:0;padding:40px}main{max-width:850px;margin:auto}.card{background:#1b2432;border:1px solid #344155;border-radius:14px;padding:22px;margin:16px 0}code{color:#8dd6b5}h1{font-size:36px;margin-bottom:4px}.muted{color:#a9b5c7}.pill{display:inline-block;background:#174b38;color:#a8f0cf;padding:5px 10px;border-radius:20px}</style></head><body><main><h1>ReconForge</h1><p class="muted">Web & API reconnaissance framework</p><p class="pill">Dashboard online</p><section class="card"><h2>System status</h2><p>API health: <code>/api/health</code></p><p>Run scans from the CLI: <code>reconforge scan -scope configs/scope.example.json</code></p></section><section class="card"><h2>Current capabilities</h2><ul><li>Explicit host scope validation</li><li>Rate-limited same-scope web crawling</li><li>HTTP status and content-type inventory</li><li>JSON evidence export</li></ul></section><p class="muted">Dashboard v0.1.0 — local development build</p></main></body></html>`))
	})
	return mux
}
