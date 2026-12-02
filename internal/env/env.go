// Package env builds the SDK discovery environment for the emulator's
// services. The CLI (`gcp-local env`) and the console Connect panel both
// render their export lines from this one list, so the two never diverge.
package env

import "fmt"

// serviceEnvVars maps a service id to the SDK discovery environment
// variable that points a client at the emulator. Services that are absent
// (Secret Manager, Tasks, Scheduler, ...) have no SDK discovery variable.
var serviceEnvVars = map[string]string{
	"storage":   "STORAGE_EMULATOR_HOST",
	"pubsub":    "PUBSUB_EMULATOR_HOST",
	"firestore": "FIRESTORE_EMULATOR_HOST",
	"bigtable":  "BIGTABLE_EMULATOR_HOST",
	"spanner":   "SPANNER_EMULATOR_HOST",
}

// serviceOrder is the fixed emission order of the services that have an
// SDK discovery variable.
var serviceOrder = []string{"storage", "pubsub", "firestore", "bigtable", "spanner"}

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
		if svc == "storage" {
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
