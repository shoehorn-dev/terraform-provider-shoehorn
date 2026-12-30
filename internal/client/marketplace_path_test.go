package client

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A slug comes from the Terraform configuration as someone typed it. Put into the path as it is,
// one with a slash or dots in it would name another route of the API, called with the provider's
// key. Every call that takes a slug escapes it, and nothing held that for any of them.
func TestMarketplace_ASlugIsOnePathSegmentWhateverItHolds(t *testing.T) {
	const slug = "../admin/a b?x=1#y"
	const escaped = "..%2Fadmin%2Fa%20b%3Fx=1%23y"
	calls := []struct {
		name string
		path string
		call func(*Client) error
	}{
		{"read", "/api/v1/marketplace/installed/" + escaped, func(c *Client) error {
			_, err := c.GetMarketplaceInstallation(context.Background(), slug)
			return err
		}},
		{"uninstall", "/api/v1/marketplace/" + escaped + "/uninstall", func(c *Client) error {
			return c.UninstallMarketplaceItem(context.Background(), slug)
		}},
		{"enable", "/api/v1/marketplace/" + escaped + "/enable", func(c *Client) error {
			return c.EnableMarketplaceItem(context.Background(), slug)
		}},
		{"disable", "/api/v1/marketplace/" + escaped + "/disable", func(c *Client) error {
			return c.DisableMarketplaceItem(context.Background(), slug)
		}},
		{"config", "/api/v1/marketplace/" + escaped + "/config", func(c *Client) error {
			_, err := c.UpdateMarketplaceItemConfig(context.Background(), slug, map[string]interface{}{"a": "b"})
			return err
		}},
	}
	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			var got, query string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got, query = r.URL.EscapedPath(), r.URL.RawQuery
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{}`)
			}))
			defer server.Close()

			if err := tc.call(NewClient(server.URL, "key", 10*time.Second)); err != nil {
				t.Fatalf("the call: %v", err)
			}
			if got != tc.path || query != "" {
				t.Errorf("the request went to %q with the query %q, want %q and no query", got, query, tc.path)
			}
		})
	}
}
