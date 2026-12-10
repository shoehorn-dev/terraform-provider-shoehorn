package resources

import (
	"errors"
	"regexp"

	"github.com/shoehorn-dev/terraform-provider-shoehorn/internal/client"
)

// trimmed matches text with no whitespace at either end: Shoehorn trims names, which would
// otherwise show as a diff on every plan.
var trimmed = regexp.MustCompile(`^\S(.*\S)?$`)

// orgChartRefusal adds a hint when an older Shoehorn doesn't know the org chart save.
func orgChartRefusal(err error) string {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) && (apiErr.Code == "" || apiErr.Code == "INVALID_REQUEST" || apiErr.Code == "EMPTY_REQUEST") {
		return err.Error() + ". The org chart needs Shoehorn 0.7.1 or later."
	}
	return err.Error()
}

// isUnknownTeam reports Shoehorn refusing a save because the team is gone.
func isUnknownTeam(err error) bool {
	var apiErr *client.APIError
	return errors.As(err, &apiErr) && apiErr.Code == "UNKNOWN_TEAM"
}
