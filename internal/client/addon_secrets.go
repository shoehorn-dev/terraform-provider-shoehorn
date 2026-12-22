package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// ErrAddonSecretsUnsupported means Shoehorn answered a 404 or 405 without ADDON_NOT_INSTALLED:
// it has no addon secrets route, which arrived in Shoehorn 0.8.0.
var ErrAddonSecretsUnsupported = errors.New("this Shoehorn has no addon secrets API: shoehorn_addon_secret needs Shoehorn 0.8.0 or later")

// addonNotInstalledCode is Shoehorn's error code when the addon isn't installed in the tenant.
const addonNotInstalledCode = "ADDON_NOT_INSTALLED"

type addonSecretKeysResponse struct {
	Keys []string `json:"keys"`
}

type setAddonSecretRequest struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// IsAddonNotInstalled reports whether Shoehorn answered that the addon isn't installed.
func IsAddonNotInstalled(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound && apiErr.Code == addonNotInstalledCode
}

func addonSecretsPath(slug string) string {
	return fmt.Sprintf("/api/v1/marketplace/%s/secrets", url.PathEscape(slug))
}

// addonSecretsError turns an answer from an older Shoehorn into ErrAddonSecretsUnsupported, so it
// never reads as a missing secret or a missing addon.
func addonSecretsError(op, slug string, err error) error {
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Code != addonNotInstalledCode &&
		(apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusMethodNotAllowed) {
		return fmt.Errorf("%s addon secrets of %q: %w (HTTP %d)", op, slug, ErrAddonSecretsUnsupported, apiErr.StatusCode)
	}
	return fmt.Errorf("%s addon secrets of %q: %w", op, slug, err)
}

// ListAddonSecretKeys returns the names of the secrets set for an installed addon. Shoehorn never
// returns their values.
func (c *Client) ListAddonSecretKeys(ctx context.Context, slug string) ([]string, error) {
	body, err := c.Get(ctx, addonSecretsPath(slug))
	if err != nil {
		return nil, addonSecretsError("list", slug, err)
	}
	var resp addonSecretKeysResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("unmarshal addon secret keys of %q: %w", slug, err)
	}
	return resp.Keys, nil
}

// SetAddonSecret sets or replaces one secret of an installed addon. The value is masked in the
// provider's logs and removed from any error text, in case a proxy echoes the request back.
func (c *Client) SetAddonSecret(ctx context.Context, slug, key, value string) error {
	if value != "" {
		ctx = tflog.MaskLogStrings(ctx, value)
	}
	_, err := c.Put(ctx, addonSecretsPath(slug), setAddonSecretRequest{Key: key, Value: value})
	if err == nil {
		return nil
	}
	return addonSecretsError("set", slug, redact(err, value))
}

// DeleteAddonSecret removes one secret of an installed addon. Removing a secret that isn't set
// succeeds.
func (c *Client) DeleteAddonSecret(ctx context.Context, slug, key string) error {
	if err := c.Delete(ctx, addonSecretsPath(slug)+"/"+url.PathEscape(key)); err != nil {
		return addonSecretsError("delete", slug, err)
	}
	return nil
}

// redactedError is err with value replaced in its text. It unwraps to err, so the APIError
// inside still answers errors.As.
type redactedError struct {
	err   error
	value string
}

func (e *redactedError) Error() string {
	return strings.ReplaceAll(e.err.Error(), e.value, "[redacted]")
}

func (e *redactedError) Unwrap() error { return e.err }

// redact hides value in err's text, including text a wrapper fixed when it was made, and in the
// message of the APIError inside, for callers that format that one directly.
func redact(err error, value string) error {
	if value == "" {
		return err
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		apiErr.Message = strings.ReplaceAll(apiErr.Message, value, "[redacted]")
	}
	return &redactedError{err: err, value: value}
}
