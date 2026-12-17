package manifest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseBytes(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "valid manifest",
			yaml: `consumer: billing-service
owner: team-billing
uses:
  - asset: pg://orders-db/public.orders.customer_id
    access: read
`,
		},
		{
			name: "missing consumer",
			yaml: `owner: team-billing
uses:
  - asset: pg://orders-db/public.orders.customer_id
    access: read
`,
			wantErr: "consumer is required",
		},
		{
			name: "missing owner",
			yaml: `consumer: billing-service
uses:
  - asset: pg://orders-db/public.orders.customer_id
    access: read
`,
			wantErr: "owner is required",
		},
		{
			name: "empty uses",
			yaml: `consumer: billing-service
owner: team-billing
uses: []
`,
			wantErr: "uses must declare at least one asset",
		},
		{
			name: "invalid URN missing path",
			yaml: `consumer: billing-service
owner: team-billing
uses:
  - asset: pg://orders-db
    access: read
`,
			wantErr: "must match scheme://host/path",
		},
		{
			name: "invalid URN missing scheme",
			yaml: `consumer: billing-service
owner: team-billing
uses:
  - asset: orders-db/public.orders.customer_id
    access: read
`,
			wantErr: "must match scheme://host/path",
		},
		{
			name: "missing access",
			yaml: `consumer: billing-service
owner: team-billing
uses:
  - asset: pg://orders-db/public.orders.customer_id
`,
			wantErr: "access is required",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseBytes("testdata/schemasync.yaml", []byte(tc.yaml))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
			if !strings.Contains(err.Error(), "testdata/schemasync.yaml") {
				t.Fatalf("expected error to include filename, got %v", err)
			}
		})
	}
}

func TestDiscover(t *testing.T) {
	dir := t.TempDir()
	svcDir := filepath.Join(dir, "services", "billing")
	if err := os.MkdirAll(svcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := []byte("consumer: billing-service\nowner: team-billing\nuses:\n  - asset: pg://orders-db/public.orders.customer_id\n    access: read\n")
	if err := os.WriteFile(filepath.Join(svcDir, "schemasync.yml"), content, 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := Discover(dir)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(got) != 1 || got[0].Consumer != "billing-service" {
		t.Fatalf("unexpected manifests: %+v", got)
	}
}
