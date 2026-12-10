package resources

import (
	"errors"
	"fmt"
	"testing"

	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

// Shoehorn trims names; a name with an outer space would show as a change on every plan.
func TestTrimmed(t *testing.T) {
	for name, want := range map[string]bool{
		"Acme": true, "A": true, "Acme Corp": true, "Åkesson & Co": true,
		" Acme": false, "Acme ": false, "\tAcme": false, " ": false, "": false,
	} {
		if got := trimmed.MatchString(name); got != want {
			t.Errorf("trimmed(%q) = %v, want %v", name, got, want)
		}
	}
}

// Removing the placement of a team that's already gone is not an error; anything else is.
func TestIsUnknownTeam(t *testing.T) {
	gone := fmt.Errorf("place team t-1: %w", &client.APIError{StatusCode: 400, Code: "UNKNOWN_TEAM"})
	if !isUnknownTeam(gone) {
		t.Error("UNKNOWN_TEAM must count as gone")
	}
	for _, err := range []error{nil, errors.New("network"), &client.APIError{Code: "INVALID_PLACEMENT"}} {
		if isUnknownTeam(err) {
			t.Errorf("isUnknownTeam(%v) = true", err)
		}
	}
}
