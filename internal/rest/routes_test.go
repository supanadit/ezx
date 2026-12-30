package rest

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
)

func TestEchoRouter(t *testing.T) {
	e := echo.New()
	r := NewEchoRouter(e)

	if r.HasRoute(http.MethodPost, "/backup/full") {
		t.Fatal("expected route not to exist yet")
	}

	r.Add(http.MethodPost, "/backup/full", func() (any, error) {
		return map[string]any{"ok": true, "type": "full"}, nil
	})
	if !r.HasRoute(http.MethodPost, "/backup/full") {
		t.Fatal("expected registered route to be reported by HasRoute")
	}

	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/backup/full", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST code = %d, want 200", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body not JSON: %v", err)
	}
	if body["ok"] != true || body["type"] != "full" {
		t.Fatalf("body = %v, want {ok:true,type:full}", body)
	}

	r.Add(http.MethodGet, "/err", func() (any, error) {
		return nil, errors.New("boom")
	})
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/err", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("error route code = %d, want 500", rec.Code)
	}

	r.Add(http.MethodGet, "/empty", func() (any, error) { return nil, nil })
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/empty", nil))
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("empty route = (%d, %q), want (200, \"\")", rec.Code, rec.Body.String())
	}
}

func TestEchoRouterSeesPreexistingRoutes(t *testing.T) {
	e := echo.New()
	e.GET("/livez", func(c echo.Context) error { return c.NoContent(http.StatusOK) })
	r := NewEchoRouter(e)
	if !r.HasRoute(http.MethodGet, "/livez") {
		t.Fatal("router should see routes registered before it was constructed")
	}
	r.Add(http.MethodGet, "/dup", func() (any, error) { return nil, nil })
	if !r.HasRoute(http.MethodGet, "/dup") {
		t.Fatal("router should see routes added through it")
	}
}
