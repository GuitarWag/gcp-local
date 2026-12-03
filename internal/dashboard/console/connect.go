// The Connect panel on the Overview page: export lines shared with
// `gcp-local env` and the fake credentials note.
package console

import (
	"github.com/GuitarWag/gcp-local/internal/auth"
	"github.com/GuitarWag/gcp-local/internal/env"
)

// connectData builds the Connect panel: one export line per enabled
// service that has an SDK discovery variable (through the same env
// package `gcp-local env` prints), and the fake credentials path.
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
		"Lines":     env.Lines(enabled, host, s.opts.Project, credsPath),
		"CredsPath": credsPath,
	}
}
