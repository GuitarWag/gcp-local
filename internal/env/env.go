// Package env builds the SDK discovery environment for the emulator's
// services. The CLI (`gcp-local env`) and the console Connect panel both
// render their export lines from this one list, so the two never diverge.
package env

import "fmt"

// serviceEnvVars maps a service id to the SDK discovery environment
// variable that points a client at the emulator. Services that are absent
// (Secret Manager, Tasks, Scheduler, ...) have no SDK discovery variable.
// Canonical service names. The enabled maps in the CLI and the console
// use these keys, so they always match the map below.
const (
	ServiceStorage   = "storage"
	ServicePubSub    = "pubsub"
	ServiceFirestore = "firestore"
	ServiceBigtable  = "bigtable"
	ServiceSpanner   = "spanner"
)

var serviceEnvVars = map[string]string{
	ServiceStorage:   "STORAGE_EMULATOR_HOST",
	ServicePubSub:    "PUBSUB_EMULATOR_HOST",
	ServiceFirestore: "FIRESTORE_EMULATOR_HOST",
	ServiceBigtable:  "BIGTABLE_EMULATOR_HOST",
	ServiceSpanner:   "SPANNER_EMULATOR_HOST",
}

// serviceOrder is the fixed emission order of the services that have an
// SDK discovery variable.
var serviceOrder = []string{ServiceStorage, ServicePubSub, ServiceFirestore, ServiceBigtable, ServiceSpanner}

// Lines returns the `export` lines for the enabled services, in the fixed
// order above, followed by the project and credentials lines (always
// emitted). Storage keeps the http:// scheme prefix its SDK expects; the
// gRPC-only variables take a bare host:port. Disabled services produce no
// line.
func Lines(enabled map[string]bool, host, project, credsPath string) []string {
	lines := make([]string, 0, len(serviceOrder)+2)
	for _, svc := range serviceOrder {
		if !enabled[svc] {
			continue
		}
		value := host
		if svc == ServiceStorage {
			value = "http://" + host
		}
		lines = append(lines, fmt.Sprintf("export %s=%s", serviceEnvVars[svc], value))
	}
	lines = append(lines,
		fmt.Sprintf("export GOOGLE_CLOUD_PROJECT=%s", project),
		fmt.Sprintf("export GOOGLE_APPLICATION_CREDENTIALS=%s", credsPath),
	)
	return lines
}
