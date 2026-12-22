package native

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestModelListProtocols(t *testing.T) {
	for _, p := range []string{"openai", "responses", "anthropic", "gemini"} {
		t.Run(p, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/prefix/models" || r.ContentLength != 0 || strings.Contains(r.URL.String(), "test-secret") {
					t.Error("unexpected model request")
				}
				auth, key, gkey := r.Header.Get("Authorization"), r.Header.Get("x-api-key"), r.Header.Get("x-goog-api-key")
				switch p {
				case "openai", "responses":
					if auth != "Bearer test-secret" || key != "" || gkey != "" {
						t.Error("wrong bearer auth")
					}
					fmt.Fprint(w, `{"data":[{"id":"one"},{"id":"one"},{"id":"bad\nname"},{"id":"vendor/two"}]}`)
				case "anthropic":
					if auth != "" || key != "test-secret" || gkey != "" || r.Header.Get("anthropic-version") == "" {
						t.Error("wrong anthropic auth")
					}
					if r.URL.Query().Get("after_id") == "one" {
						fmt.Fprint(w, `{"data":[{"id":"vendor/two"}]}`)
						return
					}
					fmt.Fprint(w, `{"data":[{"id":"one"}],"has_more":true,"last_id":"one"}`)
				case "gemini":
					if auth != "" || key != "" || gkey != "test-secret" {
						t.Error("wrong google auth")
					}
					if r.URL.Query().Get("pageToken") == "a+b" {
						fmt.Fprint(w, `{"models":[{"name":"models/vendor/two"}]}`)
						return
					}
					fmt.Fprint(w, `{"models":[{"name":"models/one","supportedGenerationMethods":["generateContent"]},{"name":"models/skip","supportedGenerationMethods":["embedContent"]}],"nextPageToken":"a+b"}`)
				}
			}))
			defer server.Close()
			c := Client{Provider: p, BaseURL: server.URL + "/prefix/", Key: "test-secret"}
			ids, err := c.ListModels(t.Context())
			if err != nil || !slices.Equal(ids, []string{"one", "vendor/two"}) {
				t.Fatal(ids, err)
			}
		})
	}
}

func TestCatalogFailureAndCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect/models":
			http.Redirect(w, r, "/exposed", 302)
		case "/exposed":
			t.Error("followed redirect")
		case "/loop/models":
			fmt.Fprint(w, `{"data":[{"id":"first"}],"has_more":true,"last_id":"first"}`)
		case "/empty/models":
			fmt.Fprint(w, `{"data":[]}`)
		default:
			http.Error(w, "test-secret", 403)
		}
	}))
	defer server.Close()
	for _, path := range []string{"/redirect", "/loop", "/empty", "/refused"} {
		c := Client{Provider: "anthropic", Key: "test-secret", BaseURL: server.URL + path}
		if ids, err := c.ListModels(t.Context()); err == nil || strings.Contains(err.Error(), "test-secret") || len(ids) != 0 {
			t.Error(path, ids, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (Client{Provider: "openai", BaseURL: server.URL, Key: "test-secret"}).ListModels(ctx); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}
