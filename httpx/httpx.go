// Package httpx regroupe les briques HTTP communes aux API OpenHexa : CORS
// d'une API publique en lecture seule, journal d'accès et erreurs de
// validation au format FastAPI.
package httpx

import (
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ValidationError décrit un paramètre invalide, dans la forme d'une entrée de
// `detail` d'un 422 FastAPI, que les clients de l'ancienne API savent lire.
type ValidationError struct {
	Loc  []string `json:"loc"`
	Msg  string   `json:"msg"`
	Type string   `json:"type"`
}

// ParseFloat lit un nombre décimal fini. NaN et ±Inf sont refusés :
// transmis à Elasticsearch, ils feraient échouer la requête en 500.
func ParseFloat(raw string) (float64, bool) {
	value, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, false
	}
	return value, true
}

// CORS : API publique en lecture seule (données ouvertes, pas de cookies ni de
// session) : CORS permissif, nécessaire puisque le frontend est servi sur une
// origine distincte (origines `*`, méthode GET, en-têtes quelconques).
func CORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") == "" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", "*")

		requestedMethod := r.Header.Get("Access-Control-Request-Method")
		if r.Method == http.MethodOptions && requestedMethod != "" {
			// Requête de pré-vérification (preflight).
			if requestedMethod != http.MethodGet {
				http.Error(w, "Disallowed CORS method", http.StatusBadRequest)
				return
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET")
			w.Header().Set("Access-Control-Max-Age", "600")
			if headers := r.Header.Get("Access-Control-Request-Headers"); headers != "" {
				w.Header().Set("Access-Control-Allow-Headers", headers)
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("OK"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// AccessLog journalise chaque requête (méthode, chemin, statut, durée).
func AccessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		slog.Info("http_request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", recorder.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"query", r.URL.RawQuery,
		)
	})
}
