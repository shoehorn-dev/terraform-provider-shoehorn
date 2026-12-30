package client

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const secretsPath = "/api/v1/marketplace/jira-sync/secrets"

func notInstalled(w http.ResponseWriter) {
	w.WriteHeader(http.StatusNotFound)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "ADDON_NOT_INSTALLED", "message": "This addon isn't installed"}})
}

// noRoute is what a Shoehorn before 0.8.0 answers: chi's plain 404, no error code.
func noRoute(w http.ResponseWriter) {
	http.Error(w, "404 page not found", http.StatusNotFound)
}

func TestListAddonSecretKeys(t *testing.T) {
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != secretsPath {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []string{"api_token", "webhook_secret"}})
	})
	keys, err := setupClientWithServer(server).ListAddonSecretKeys(testCtx(), "jira-sync")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(keys, []string{"api_token", "webhook_secret"}) {
		t.Fatalf("keys = %v", keys)
	}
}

func TestSetAddonSecret_SendsKeyAndValue(t *testing.T) {
	var got map[string]string
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != secretsPath {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got)
		w.WriteHeader(http.StatusNoContent)
	})
	if err := setupClientWithServer(server).SetAddonSecret(testCtx(), "jira-sync", "api_token", "s3cret"); err != nil {
		t.Fatal(err)
	}
	if got["key"] != "api_token" || got["value"] != "s3cret" {
		t.Fatalf("body = %v", got)
	}
}

func TestDeleteAddonSecret_EscapesTheKey(t *testing.T) {
	called := false
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.Method != http.MethodDelete || r.URL.EscapedPath() != secretsPath+"/api%20token" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.EscapedPath())
		}
		w.WriteHeader(http.StatusNoContent)
	})
	if err := setupClientWithServer(server).DeleteAddonSecret(testCtx(), "jira-sync", "api token"); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("no DELETE reached Shoehorn")
	}
}

// Each call tells "the addon isn't installed" apart from "this Shoehorn has no such route":
// the first is a state the resource acts on, the second is an old server that must not look
// like a missing secret.
func TestAddonSecretCalls_NotInstalledVersusNoRoute(t *testing.T) {
	calls := map[string]func(c *Client) error{
		"list": func(c *Client) error {
			_, err := c.ListAddonSecretKeys(testCtx(), "jira-sync")
			return err
		},
		"set":    func(c *Client) error { return c.SetAddonSecret(testCtx(), "jira-sync", "api_token", "v") },
		"delete": func(c *Client) error { return c.DeleteAddonSecret(testCtx(), "jira-sync", "api_token") },
	}
	answers := map[string]http.HandlerFunc{
		"not installed": func(w http.ResponseWriter, _ *http.Request) { notInstalled(w) },
		"no route":      func(w http.ResponseWriter, _ *http.Request) { noRoute(w) },
		"method not allowed": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusMethodNotAllowed)
		},
	}
	for callName, call := range calls {
		for answerName, answer := range answers {
			t.Run(callName+"/"+answerName, func(t *testing.T) {
				err := call(setupClientWithServer(newTestServer(t, answer)))
				if err == nil {
					t.Fatal("want an error")
				}
				wantNotInstalled := answerName == "not installed"
				if IsAddonNotInstalled(err) != wantNotInstalled {
					t.Fatalf("IsAddonNotInstalled = %v for %v", !wantNotInstalled, err)
				}
				if wantNotInstalled {
					return
				}
				if !errors.Is(err, ErrAddonSecretsUnsupported) {
					t.Fatalf("want ErrAddonSecretsUnsupported, got %v", err)
				}
				if IsNotFound(err) {
					t.Fatalf("an old server must not read as a missing secret: %v", err)
				}
				if !strings.Contains(err.Error(), "0.8.0") {
					t.Fatalf("the error must name the version it needs: %v", err)
				}
			})
		}
	}
}

func TestAddonSecretCalls_KeepShoehornsMessage(t *testing.T) {
	server := newTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
			"code":    "SECRET_NOT_DECLARED",
			"message": `"api_tokn" isn't a secret this addon declares. Its secrets: api_token.`,
		}})
	})
	err := setupClientWithServer(server).SetAddonSecret(testCtx(), "jira-sync", "api_tokn", "v")
	if err == nil || !strings.Contains(err.Error(), "Its secrets: api_token.") {
		t.Fatalf("err = %v", err)
	}
	if IsAddonNotInstalled(err) || errors.Is(err, ErrAddonSecretsUnsupported) {
		t.Fatalf("a 422 is neither: %v", err)
	}
}

// The value never shows up in an error, whatever the server answers: a 4xx comes back at once, a
// 5xx after the client's retries, wrapped.
func TestSetAddonSecret_ErrorNeverCarriesTheValue(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusBadGateway} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				w.WriteHeader(status)
				_, _ = w.Write(raw)
			})
			err := setupClientWithServer(server).SetAddonSecret(testCtx(), "jira-sync", "api_token", "hunter2-value")
			if err == nil {
				t.Fatal("want an error")
			}
			if strings.Contains(err.Error(), "hunter2-value") {
				t.Fatalf("the error echoes the secret: %v", err)
			}
			if !strings.Contains(err.Error(), "[redacted]") {
				t.Fatalf("the error should still say what came back: %v", err)
			}
		})
	}
}
