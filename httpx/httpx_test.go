package httpx

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseFloatRejectsNonFiniteValues(t *testing.T) {
	for raw, ok := range map[string]bool{"1.5": true, " -3 ": true, "NaN": false, "Inf": false, "-inf": false, "x": false, "": false} {
		if _, got := ParseFloat(raw); got != ok {
			t.Errorf("ParseFloat(%q) ok=%v, attendu %v", raw, got, ok)
		}
	}
}

func TestCORSPreflightOnlyAllowsGET(t *testing.T) {
	handler := CORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("un preflight ne doit pas atteindre le handler")
	}))
	for method, want := range map[string]int{"GET": 200, "DELETE": 400} {
		request := httptest.NewRequest(http.MethodOptions, "/", nil)
		request.Header.Set("Origin", "https://openhexa.fr")
		request.Header.Set("Access-Control-Request-Method", method)
		response := httptest.NewRecorder()

		handler.ServeHTTP(response, request)

		if response.Code != want || response.Header().Get("Access-Control-Allow-Origin") != "*" {
			t.Errorf("%s : %d %v", method, response.Code, response.Header())
		}
	}
}
