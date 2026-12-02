package server

import (
	"encoding/json"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/http/pprof"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"github.com/ozontech/seq-ui/logger"
	"github.com/ozontech/seq-ui/swagger"
)

const swaggerUIPrefix = "/docs/"
const swaggerJSONPath = "/swagger.json"

func serveHealth(mux *chi.Mux) {
	mux.HandleFunc("/live", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{}"))
	})
	mux.HandleFunc("/ready", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{}"))
	})
}

func defSwagger(host, basePath string) ([]byte, error) {
	s := swagger.GetSpec()
	s.Host = host
	s.BasePath = basePath

	def, err := json.Marshal(s)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal swagger spec: %w", err)
	}
	return def, nil
}

// serveSwaggerUI serves the docs UI and the OpenAPI spec on the debug server.
// URLs returned to the browser carry the external path prefix from
// X-Forwarded-Prefix, incoming requests reach the service without it.
func serveSwaggerUI(mux *chi.Mux, apiPort string) {
	_ = mime.AddExtensionType(".svg", "image/svg+xml")

	// redirect /docs/swagger.json -> /swagger.json keeping the external path prefix
	mux.Get(swaggerUIPrefix[:len(swaggerUIPrefix)-1]+swaggerJSONPath, func(w http.ResponseWriter, r *http.Request) {
		//nolint:gosec // G710: the prefix is set outside the service, not by the client
		http.Redirect(w, r, r.Header.Get("X-Forwarded-Prefix")+swaggerJSONPath, http.StatusMovedPermanently)
	})

	mux.HandleFunc(swaggerJSONPath, func(w http.ResponseWriter, r *http.Request) {
		if h, _, err := net.SplitHostPort(r.Host); err == nil {
			r.Host = net.JoinHostPort(h, apiPort)
		}

		def, err := defSwagger(r.Host, r.Header.Get("X-Forwarded-Prefix"))
		if err != nil {
			logger.Error("failed to get swagger def", zap.Error(err))
			http.Error(w, "failed to get swagger def", http.StatusInternalServerError)
			return
		}

		logger.Info("swagger.json req", zap.String("host", r.Host), zap.String("prefix", r.Header.Get("X-Forwarded-Prefix")))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(def)
	})

	// redirect /docs -> /docs/ keeping the external path prefix
	mux.Get(swaggerUIPrefix[:len(swaggerUIPrefix)-1], func(w http.ResponseWriter, r *http.Request) {
		//nolint:gosec // G710: the prefix is set outside the service, not by the client
		http.Redirect(w, r, r.Header.Get("X-Forwarded-Prefix")+swaggerUIPrefix, http.StatusMovedPermanently)
	})

	mux.Handle(swaggerUIPrefix+"*", http.StripPrefix(swaggerUIPrefix, http.FileServer(swagger.GetUI())))
}

func servePprof(mux *chi.Mux) {
	mux.HandleFunc("/debug/pprof/*", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
}
