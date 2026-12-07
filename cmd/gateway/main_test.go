package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alexferl/zerohttp/zhtest"

	"github.com/alexferl/zerohttp-example-gateway/internal/config"
)

func TestNewAppRoutes(t *testing.T) {
	cfg := config.Default()
	cfg.Gateway.LoadShedding.Enabled = false

	backend := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Backend", "yes")
		w.WriteHeader(http.StatusOK)
	})

	app := newApp(cfg, backend)
	ts := httptest.NewServer(app)
	t.Cleanup(ts.Close)

	resp, err := http.Get(ts.URL + "/livez")
	zhtest.AssertNoError(t, err)
	zhtest.AssertEqual(t, http.StatusOK, resp.StatusCode)
	_ = resp.Body.Close()

	// Paths not owned by a health endpoint go to the gateway.
	resp, err = http.Get(ts.URL + "/api/users")
	zhtest.AssertNoError(t, err)
	zhtest.AssertEqual(t, http.StatusOK, resp.StatusCode)
	zhtest.AssertEqual(t, "yes", resp.Header.Get("X-Backend"))
	_ = resp.Body.Close()

	// HEAD is served by the GET catch-all.
	req, err := http.NewRequest(http.MethodHead, ts.URL+"/api/users", nil)
	zhtest.AssertNoError(t, err)
	resp, err = http.DefaultClient.Do(req)
	zhtest.AssertNoError(t, err)
	zhtest.AssertEqual(t, http.StatusOK, resp.StatusCode)
	_ = resp.Body.Close()
}
