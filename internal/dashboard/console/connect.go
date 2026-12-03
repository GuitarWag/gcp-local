// The Connect panel on the Overview page: export lines shared with
// `gcp-local env`, the fake credentials path, and SDK examples.
package console

import (
	"fmt"

	"github.com/GuitarWag/gcp-local/internal/auth"
	"github.com/GuitarWag/gcp-local/internal/env"
)

// goExample mirrors newClient in tests/go/storage_test.go; %s is the host.
const goExample = `import (
	"context"

	"cloud.google.com/go/storage"
	"google.golang.org/api/option"
)

ctx := context.Background()
client, err := storage.NewClient(ctx,
	option.WithoutAuthentication(),
	option.WithEndpoint("http://%s/storage/v1/"),
)
if err != nil {
	panic(err)
}
if err := client.Bucket("my-bucket").Create(ctx, "local-project", nil); err != nil {
	panic(err)
}`

// pythonExample mirrors the storage_client fixture in
// tests/python/conftest.py; %s is the host.
const pythonExample = `from google.auth.credentials import AnonymousCredentials
from google.cloud import storage

client = storage.Client(
    project="local-project",
    credentials=AnonymousCredentials(),
    client_options={"api_endpoint": "http://%s"},
)
client.bucket("my-bucket").create()`

// typescriptExample mirrors newClient in tests/typescript/storage.test.ts;
// %s is the host.
const typescriptExample = `import { Storage } from "@google-cloud/storage";

const storage = new Storage({
  projectId: "local-project",
  apiEndpoint: "http://%s",
});
await storage.createBucket("my-bucket");`

// connectData builds the Connect panel: one export line per enabled
// service that has an SDK discovery variable (through the same env
// package `gcp-local env` prints), the fake credentials path, and the
// SDK example for each language.
func (s *Service) connectData(host string) map[string]any {
	credsPath := auth.FakeCredsPathOrFallback()
	enabled := map[string]bool{
		env.ServiceStorage:   s.opts.Storage != nil,
		env.ServicePubSub:    s.opts.PubSub != nil,
		env.ServiceFirestore: s.opts.Firestore != nil,
		env.ServiceBigtable:  s.opts.Bigtable != nil,
		env.ServiceSpanner:   s.opts.Spanner != nil,
	}
	return map[string]any{
		"Lines":             env.Lines(enabled, host, s.opts.Project, credsPath),
		"CredsPath":         credsPath,
		"GoExample":         fmt.Sprintf(goExample, host),
		"PythonExample":     fmt.Sprintf(pythonExample, host),
		"TypeScriptExample": fmt.Sprintf(typescriptExample, host),
	}
}
