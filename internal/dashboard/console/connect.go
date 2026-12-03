// The Connect panel on the Overview page: export lines shared with
// `gcp-local env` and the fake credentials note.
package console

import (
	"github.com/GuitarWag/gcp-local/internal/auth"
	"github.com/GuitarWag/gcp-local/internal/env"
)

// credsFallback matches the CLI's fallback for an unresolvable home
// directory, so the panel and `gcp-local env` always print the same path.
const credsFallback = "/tmp/gcp-local-creds.json"

// connectData builds the Connect panel: one export line per enabled
// service that has an SDK discovery variable (through the same env
// package `gcp-local env` prints), and the fake credentials path.
func (s *Service) connectData(host string) map[string]any {
	credsPath, err := auth.FakeCredsPath()
	if err != nil {
		credsPath = credsFallback
	}
	enabled := map[string]bool{
		"storage":   s.opts.Storage != nil,
		"pubsub":    s.opts.PubSub != nil,
		"firestore": s.opts.Firestore != nil,
		"bigtable":  s.opts.Bigtable != nil,
		"spanner":   s.opts.Spanner != nil,
	}
	return map[string]any{
		"Lines":     env.Lines(enabled, host, s.opts.Project, credsPath),
		"CredsPath": credsPath,
	}
}
