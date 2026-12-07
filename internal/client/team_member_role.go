package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// ErrMemberRoleChangeUnsupported means the Shoehorn server has no endpoint for changing a team
// member's role in place (PATCH /admin/teams/{id}/members/{memberId}); it predates it.
var ErrMemberRoleChangeUnsupported = errors.New("this Shoehorn version can't change a team member's role")

type teamMemberResponse struct {
	Member TeamMember `json:"member"`
}

// UpdateTeamMemberRole changes the role of one membership, by the membership's id.
func (c *Client) UpdateTeamMemberRole(ctx context.Context, teamID, memberID, role string) (*TeamMember, error) {
	path := fmt.Sprintf("/api/v1/admin/teams/%s/members/%s", url.PathEscape(teamID), url.PathEscape(memberID))
	body, err := c.Patch(ctx, path, map[string]string{"role": role})
	if err != nil {
		var apiErr *APIError
		// A Shoehorn without the endpoint answers 405: the DELETE on the same path exists.
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusMethodNotAllowed {
			return nil, fmt.Errorf("change role of team member %s: %w", memberID, ErrMemberRoleChangeUnsupported)
		}
		return nil, fmt.Errorf("change role of team member %s: %w", memberID, err)
	}

	var resp teamMemberResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("unmarshal team member response: %w", err)
	}
	return &resp.Member, nil
}
