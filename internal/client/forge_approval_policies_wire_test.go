package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The body below is what Shoehorn sends: timestamps as {seconds, nanos}
// objects, and conditions with fields the provider does not manage.
const serverShapedPolicy = `{"policy":{
	"id":"ap-1","name":"Security Review","enabled":true,"priority":7,
	"conditions":{"actions":["github.repo.create"],"require_for_production":true,"metadata_matches":{"env":"prod"}},
	"approval_chain":[{"name":"Security","approvers":["u1"]}],
	"auto_approve_after":3600,
	"created_at":{"seconds":1748772000,"nanos":5},
	"updated_at":{"seconds":1748772000}
}}`

func TestGetApprovalPolicy_ServerShapedBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write([]byte(serverShapedPolicy)); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	policy, err := NewClient(server.URL, "key", 30*time.Second).GetApprovalPolicy(context.Background(), "ap-1")
	if err != nil {
		t.Fatalf("GetApprovalPolicy() error = %v", err)
	}
	if policy.CreatedAt != "2025-06-01T10:00:00Z" {
		t.Errorf("CreatedAt = %q, want 2025-06-01T10:00:00Z", policy.CreatedAt)
	}
	if policy.UpdatedAt != "2025-06-01T10:00:00Z" {
		t.Errorf("UpdatedAt = %q, want 2025-06-01T10:00:00Z", policy.UpdatedAt)
	}
	if policy.Priority != 7 || policy.AutoApproveAfter != 3600 {
		t.Errorf("Priority = %d, AutoApproveAfter = %d", policy.Priority, policy.AutoApproveAfter)
	}
	if policy.Conditions == nil || !policy.Conditions.RequireForProduction {
		t.Fatalf("Conditions = %+v, want require_for_production", policy.Conditions)
	}
	if string(policy.Conditions.MetadataMatches) != `{"env":"prod"}` {
		t.Errorf("MetadataMatches = %s", policy.Conditions.MetadataMatches)
	}
}

func TestTimestamp_UnmarshalJSON(t *testing.T) {
	// CI runs in UTC, where a missing UTC conversion would go unnoticed.
	local := time.Local
	time.Local = time.FixedZone("T", 3600)
	t.Cleanup(func() { time.Local = local })

	tests := []struct {
		name, in, want string
		wantErr        bool
	}{
		{"RFC 3339 string", `"2025-06-01T10:00:00Z"`, "2025-06-01T10:00:00Z", false},
		{"seconds and nanos object", `{"seconds":1748772000,"nanos":1}`, "2025-06-01T10:00:00Z", false},
		{"null", `null`, "", false},
		{"empty object", `{}`, "", false},
		{"number", `12`, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got Timestamp
			err := got.UnmarshalJSON([]byte(tt.in))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if string(got) != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
