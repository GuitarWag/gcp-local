package gcplocaltest

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"cloud.google.com/go/storage"
	"google.golang.org/api/iterator"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

const hmacEmail = "sa@example.com"

func listHMACKeys(t *testing.T, client *storage.Client, project string, opts ...storage.HMACKeyOption) []*storage.HMACKey {
	t.Helper()
	ctx := context.Background()
	it := client.ListHMACKeys(ctx, project, opts...)
	var keys []*storage.HMACKey
	for {
		k, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			t.Fatalf("iterate hmac keys: %v", err)
		}
		keys = append(keys, k)
	}
	return keys
}

func TestStorageHMACKeyCreate(t *testing.T) {
	em := testutil.Start(t)
	client := newClient(t, em)
	defer client.Close()

	ctx := context.Background()
	hk, err := client.CreateHMACKey(ctx, project, hmacEmail)
	if err != nil {
		t.Fatalf("CreateHMACKey: %v", err)
	}
	if hk.State != storage.Active {
		t.Errorf("state = %q, want %q", hk.State, storage.Active)
	}
	if hk.ServiceAccountEmail != hmacEmail {
		t.Errorf("serviceAccountEmail = %q, want %q", hk.ServiceAccountEmail, hmacEmail)
	}
	if hk.AccessID == "" {
		t.Error("AccessID is empty")
	}
	if hk.Secret == "" {
		t.Error("Secret is empty at create time")
	}
	if hk.ID != project+"/"+hk.AccessID {
		t.Errorf("ID = %q, want %q", hk.ID, project+"/"+hk.AccessID)
	}
	if hk.CreatedTime.IsZero() {
		t.Error("CreatedTime is zero")
	}
}

func TestStorageHMACKeyListFiltersAndDelete(t *testing.T) {
	em := testutil.Start(t)
	client := newClient(t, em)
	defer client.Close()

	ctx := context.Background()
	hk, err := client.CreateHMACKey(ctx, project, hmacEmail)
	if err != nil {
		t.Fatalf("CreateHMACKey: %v", err)
	}

	filtered := listHMACKeys(t, client, project, storage.ForHMACKeyServiceAccountEmail(hmacEmail))
	if len(filtered) != 1 {
		t.Fatalf("filtered list len = %d, want 1", len(filtered))
	}
	if filtered[0].AccessID != hk.AccessID {
		t.Errorf("list accessID = %q, want %q", filtered[0].AccessID, hk.AccessID)
	}

	// A different email does not match the filter.
	if _, err := client.CreateHMACKey(ctx, project, "other@example.com"); err != nil {
		t.Fatalf("CreateHMACKey second: %v", err)
	}
	filtered = listHMACKeys(t, client, project, storage.ForHMACKeyServiceAccountEmail(hmacEmail))
	if len(filtered) != 1 {
		t.Errorf("filtered list after second create len = %d, want 1", len(filtered))
	}

	hkh := client.HMACKeyHandle(project, hk.AccessID)
	if err := hkh.Delete(ctx); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	active := listHMACKeys(t, client, project)
	for _, k := range active {
		if k.AccessID == hk.AccessID {
			t.Errorf("deleted key %q still in the default list", k.AccessID)
		}
	}
	deleted := listHMACKeys(t, client, project,
		storage.ForHMACKeyServiceAccountEmail(hmacEmail), storage.ShowDeletedHMACKeys())
	if len(deleted) != 1 {
		t.Fatalf("showDeleted list len = %d, want 1", len(deleted))
	}
	if deleted[0].State != storage.Deleted {
		t.Errorf("deleted key state = %q, want %q", deleted[0].State, storage.Deleted)
	}
}

func TestStorageHMACKeyListPagination(t *testing.T) {
	em := testutil.Start(t)
	client := newClient(t, em)
	defer client.Close()

	ctx := context.Background()
	const total = 8
	want := make(map[string]bool, total)
	for range total {
		hk, err := client.CreateHMACKey(ctx, project, hmacEmail)
		if err != nil {
			t.Fatalf("CreateHMACKey: %v", err)
		}
		want[hk.AccessID] = true
	}

	// Follow the SDK iterator across pages of two and record the page
	// boundaries to prove that several pages happened.
	it := client.ListHMACKeys(ctx, project)
	it.PageInfo().MaxSize = 2
	got := make(map[string]bool, total)
	pages := 1
	for {
		k, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			t.Fatalf("iterate hmac keys: %v", err)
		}
		if got[k.AccessID] {
			t.Errorf("accessID %q appears twice across pages", k.AccessID)
		}
		got[k.AccessID] = true
		if it.PageInfo().Remaining() == 0 {
			pages++
		}
	}
	if pages < 2 {
		t.Fatalf("iteration used %d page(s), want several", pages)
	}
	for id := range want {
		if !got[id] {
			t.Errorf("accessID %q missing from paged listing", id)
		}
	}
	if len(got) != total {
		t.Errorf("paged listing len = %d, want %d", len(got), total)
	}

	// A pageToken past the end is invalid.
	base := em.URL("/storage/v1/projects/" + project + "/hmacKeys?maxResults=2&pageToken=999")
	resp, _ := doJSON(t, http.MethodGet, base, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("pageToken past end: got %d, want 400", resp.StatusCode)
	}
}

func TestStorageHMACKeyGetUpdateDelete(t *testing.T) {
	em := testutil.Start(t)
	client := newClient(t, em)
	defer client.Close()

	ctx := context.Background()
	hk, err := client.CreateHMACKey(ctx, project, hmacEmail)
	if err != nil {
		t.Fatalf("CreateHMACKey: %v", err)
	}
	hkh := client.HMACKeyHandle(project, hk.AccessID)

	got, err := hkh.Get(ctx)
	if err != nil {
		t.Fatalf("hkh.Get: %v", err)
	}
	if got.Secret != "" {
		t.Errorf("Get returned secret %q, want none", got.Secret)
	}
	if got.State != storage.Active {
		t.Errorf("state = %q, want %q", got.State, storage.Active)
	}
	if got.Etag == "" {
		t.Error("Etag is empty")
	}
	if got.UpdatedTime.IsZero() {
		t.Error("UpdatedTime is zero")
	}

	if _, err := hkh.Update(ctx, storage.HMACKeyAttrsToUpdate{State: storage.Inactive}); err != nil {
		t.Fatalf("Update to INACTIVE: %v", err)
	}
	got, err = hkh.Get(ctx)
	if err != nil {
		t.Fatalf("hkh.Get after INACTIVE update: %v", err)
	}
	if got.State != storage.Inactive {
		t.Errorf("state = %q, want %q", got.State, storage.Inactive)
	}

	if _, err := hkh.Update(ctx, storage.HMACKeyAttrsToUpdate{State: storage.Active}); err != nil {
		t.Fatalf("Update to ACTIVE: %v", err)
	}
	got, err = hkh.Get(ctx)
	if err != nil {
		t.Fatalf("hkh.Get after ACTIVE update: %v", err)
	}
	if got.State != storage.Active {
		t.Errorf("state = %q, want %q", got.State, storage.Active)
	}

	if err := hkh.Delete(ctx); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := hkh.Get(ctx); err == nil {
		t.Error("hkh.Get after delete: expected error, got nil")
	}
}

func TestStorageGetServiceAccount(t *testing.T) {
	em := testutil.Start(t)
	client := newClient(t, em)
	defer client.Close()

	ctx := context.Background()
	email, err := client.ServiceAccount(ctx, project)
	if err != nil {
		t.Fatalf("ServiceAccount: %v", err)
	}
	const want = "gcp-local@local-project.iam.gserviceaccount.com"
	if email != want {
		t.Errorf("email = %q, want %q", email, want)
	}
}

// TestStorageHMACKeyRawErrors uses raw HTTP because the SDK refuses a blank
// service account email client-side.
func TestStorageHMACKeyRawErrors(t *testing.T) {
	em := testutil.Start(t)
	client := newClient(t, em)
	defer client.Close()

	base := em.URL("/storage/v1/projects/" + project + "/hmacKeys")

	resp, body := doJSON(t, http.MethodPost, base+"?serviceAccountEmail=", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("blank email: got %d, want 400; body %s", resp.StatusCode, body)
	}

	unknown := base + "/GOOGUNKNOWN0000000000000000000000000000"
	resp, body = doJSON(t, http.MethodGet, unknown, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET unknown: got %d, want 404; body %s", resp.StatusCode, body)
	}
	if resp.Header.Get("X-Goog-Gcs-Base-Ts") == "" {
		t.Error("GET unknown: X-Goog-Gcs-Base-Ts header missing")
	}

	resp, body = doJSON(t, http.MethodDelete, unknown, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("DELETE unknown: got %d, want 404; body %s", resp.StatusCode, body)
	}
	if resp.Header.Get("X-Goog-Gcs-Base-Ts") == "" {
		t.Error("DELETE unknown: X-Goog-Gcs-Base-Ts header missing")
	}

	resp, body = doJSON(t, http.MethodPut, unknown, map[string]string{"state": "BOGUS"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("PUT unknown with bogus state: got %d, want 400; body %s", resp.StatusCode, body)
	}
}

func TestStorageServiceAccountMethodNotAllowed(t *testing.T) {
	em := testutil.Start(t)
	client := newClient(t, em)
	defer client.Close()

	base := em.URL("/storage/v1/projects/" + project + "/serviceAccount")
	resp, _ := doJSON(t, http.MethodPost, base, nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST serviceAccount: got %d, want 405", resp.StatusCode)
	}
	resp, _ = doJSON(t, http.MethodDelete, base, nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("DELETE serviceAccount: got %d, want 405", resp.StatusCode)
	}
}
