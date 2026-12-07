package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestUpdateTeamMemberRole_Success(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &gotBody); err != nil {
			t.Errorf("request body: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"member": map[string]any{"id": "mem-1", "team_id": "team-1", "user_id": "ana", "role": "manager"},
		})
	}))
	defer server.Close()

	c := NewClient(server.URL, "key", 30*time.Second)
	member, err := c.UpdateTeamMemberRole(context.Background(), "team-1", "mem-1", "manager")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotMethod != http.MethodPatch || gotPath != "/api/v1/admin/teams/team-1/members/mem-1" {
		t.Errorf("request = %s %s, want PATCH /api/v1/admin/teams/team-1/members/mem-1", gotMethod, gotPath)
	}
	if len(gotBody) != 1 || gotBody["role"] != "manager" {
		t.Errorf("request body = %v, want only the role", gotBody)
	}
	if member.ID != "mem-1" || member.UserID != "ana" || member.Role != "manager" {
		t.Errorf("member = %+v", member)
	}
}

// A Shoehorn release without the endpoint answers 405: the DELETE on the same path exists.
func TestUpdateTeamMemberRole_OlderServerIsUnsupported(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
	defer server.Close()

	c := NewClient(server.URL, "key", 30*time.Second)
	_, err := c.UpdateTeamMemberRole(context.Background(), "team-1", "mem-1", "manager")
	if !errors.Is(err, ErrMemberRoleChangeUnsupported) {
		t.Fatalf("err = %v, want ErrMemberRoleChangeUnsupported", err)
	}
}

// A 404 without an error code comes from something in front of Shoehorn (a proxy or ingress),
// not from an old Shoehorn; it isn't reported as "upgrade".
func TestUpdateTeamMemberRole_ProxyNotFoundIsNotUnsupported(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("<html>404 Not Found</html>"))
	}))
	defer server.Close()

	c := NewClient(server.URL, "key", 30*time.Second)
	_, err := c.UpdateTeamMemberRole(context.Background(), "team-1", "mem-1", "manager")
	if err == nil || errors.Is(err, ErrMemberRoleChangeUnsupported) {
		t.Fatalf("err = %v, want a plain error", err)
	}
}

// A real 404 from the endpoint names what is missing; it is not mistaken for an old server.
func TestUpdateTeamMemberRole_MemberNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{"code": "MEMBER_NOT_FOUND", "message": "Member not found"},
		})
	}))
	defer server.Close()

	c := NewClient(server.URL, "key", 30*time.Second)
	_, err := c.UpdateTeamMemberRole(context.Background(), "team-1", "mem-1", "manager")
	if errors.Is(err, ErrMemberRoleChangeUnsupported) {
		t.Fatalf("a MEMBER_NOT_FOUND is not an old server: %v", err)
	}
	if !IsNotFound(err) {
		t.Fatalf("err = %v, want a not-found error", err)
	}
}
