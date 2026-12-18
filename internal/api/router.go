package api

import (
	"net/http"
	"path/filepath"

	"emailvalidator/pkg/monitoring"
)

// NewRouter wires the production HTTP routes. assetRoot is the directory
// containing static/ and openapi.yaml.
func NewRouter(handler *Handler, auth BearerAuth, assetRoot string) http.Handler {
	finalMux := http.NewServeMux()

	fs := http.FileServer(http.Dir(filepath.Join(assetRoot, "static")))
	finalMux.Handle("/static/", http.StripPrefix("/static/", fs))
	finalMux.HandleFunc("/openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		http.ServeFile(w, r, filepath.Join(assetRoot, "openapi.yaml"))
	})
	finalMux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.ServeFile(w, r, filepath.Join(assetRoot, "static", "index.html"))
			return
		}
		fs.ServeHTTP(w, r)
	})

	apiMux := http.NewServeMux()
	handler.RegisterRoutes(apiMux)

	// Protect the entire API subtree (including future routes). Reject
	// unauthorized requests before monitoring or validation runs.
	finalMux.Handle("/api/", http.StripPrefix("/api", auth.Wrap(monitoring.MetricsMiddleware(apiMux))))

	// Keep Prometheus scraping independent of API authentication.
	finalMux.Handle("/metrics", monitoring.MetricsMiddleware(monitoring.PrometheusHandler()))
	return finalMux
}
