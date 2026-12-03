// The Connect panel on the Overview page: export lines shared with
// `gcp-local env`, the fake credentials path, and SDK examples.
package console

import (
	"fmt"

	"github.com/GuitarWag/gcp-local/internal/auth"
	"github.com/GuitarWag/gcp-local/internal/env"
)

// goExample is a complete program; %s is the host.
const goExample = `package main

import (
	"context"
	"fmt"

	"cloud.google.com/go/storage"
	"google.golang.org/api/option"
)

func main() {
	ctx := context.Background()
	client, err := storage.NewClient(ctx,
		option.WithoutAuthentication(),
		option.WithEndpoint("http://%s/storage/v1/"),
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer client.Close()

	if err := client.Bucket("my-bucket").Create(ctx, "local-project", nil); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("bucket created")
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
const [bucket] = await storage.createBucket("my-bucket");
console.log(bucket.name);`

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
