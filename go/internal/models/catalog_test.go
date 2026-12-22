package models

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCatalogCacheAndPartialFailure(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "test-api-key")
	t.Setenv("OPENAI_RESPONSES_API_KEY", "")
	t.Setenv("OPENAI_RESPONSES_BASE_URL", "")
	t.Setenv("ANTHROPIC_API_KEY", "two")
	t.Setenv("ANTHROPIC_MODEL", "backup")
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") == "two" {
			http.Error(w, "test", 404)
			return
		}
		switch requests.Add(1) {
		case 1:
			fmt.Fprint(w, `{"data":[{"id":"alpha"},{"id":"gemini/vendor"}]}`)
		case 2:
			http.Error(w, "test", 500)
		default:
			fmt.Fprint(w, `{"data":[{"id":"beta"}]}`)
		}
	}))
	defer srv.Close()
	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
	s := State{Name: "anthropic/current"}
	first := s.Discover(t.Context(), false)
	want := []string{"openai/alpha", "openai/gemini/vendor", "responses/alpha", "responses/gemini/vendor", "anthropic/backup"}
	if !slices.Equal(first.APIChoices(), want) || !strings.Contains(first.CatalogNotice(), "anthropic（预设）") {
		t.Fatal(first.APIChoices(), first.CatalogNotice())
	}
	cached := first.Discover(t.Context(), false)
	if requests.Load() != 1 {
		t.Fatal("duplicate request")
	}
	stale := cached.Discover(t.Context(), true)
	if requests.Load() != 2 || !slices.Equal(stale.APIChoices(), want) || !strings.Contains(stale.CatalogNotice(), "openai（缓存）") {
		t.Fatal(stale.APIChoices(), stale.CatalogNotice())
	}
	for i := range stale.apiModels {
		stale.apiModels[i].checked = time.Now().Add(-2 * catalogTTL)
	}
	updated := stale.Discover(t.Context(), false)
	if !slices.Contains(updated.APIChoices(), "openai/beta") || slices.Contains(updated.APIChoices(), "responses/alpha") || requests.Load() != 3 {
		t.Fatal(updated.APIChoices())
	}
	t.Setenv("OPENAI_API_KEY", "rotated")
	_ = updated.Discover(t.Context(), false)
	if requests.Load() != 4 {
		t.Fatal("reused cache across credentials")
	}
}

func TestDedicatedResponsesKey(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "http://legacy.invalid")
	t.Setenv("OPENAI_RESPONSES_API_KEY", "dedicated")
	t.Setenv("OPENAI_RESPONSES_BASE_URL", "")
	c := apiClient("responses")
	if c.Key != "dedicated" || c.BaseURL != "https://api.openai.com/v1" {
		t.Error("misrouted dedicated key")
	}
}
