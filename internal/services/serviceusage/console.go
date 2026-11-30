package serviceusage

import (
	"fmt"
	"net/http"
)

const fieldState = "state"

// consoleError carries the HTTP status the console handler maps into a
// GCP-style error body via errors.As on interface{ StatusCode() int }.
type consoleError struct {
	status int
	msg    string
}

func (e *consoleError) Error() string   { return e.msg }
func (e *consoleError) StatusCode() int { return e.status }

func consoleErr(status int, msg string) error {
	return &consoleError{status: status, msg: msg}
}

func storeErr(err error) error {
	return consoleErr(http.StatusInternalServerError, err.Error())
}

func consoleRow(entry catalogEntry, stateStr string) map[string]any {
	return map[string]any{
		"name":     entry.Name,
		"title":    entry.Title,
		fieldState: stateStr,
	}
}

// ConsoleServices lists every catalog service in static catalog order —
// the same order the REST list returns — one row per service. An absent
// record means ENABLED.
func (s *Service) ConsoleServices() ([]map[string]any, error) {
	rows := make([]map[string]any, 0, len(catalog))
	for _, entry := range catalog {
		rows = append(rows, consoleRow(entry, s.getServiceState(s.project, entry.Name)))
	}
	return rows, nil
}

// ConsoleEnableService enables one service and returns the refreshed row.
// Idempotent: an already-ENABLED service stays ENABLED. An unknown name
// errors with status 404.
func (s *Service) ConsoleEnableService(name string) (map[string]any, error) {
	entry, ok := catalogLookup(name)
	if !ok {
		return nil, consoleErr(http.StatusNotFound, fmt.Sprintf(errServiceNotFound, name))
	}
	if err := s.putServiceState(s.project, name, stateEnabled); err != nil {
		return nil, storeErr(err)
	}
	return consoleRow(entry, stateEnabled), nil
}

// ConsoleDisableService disables one service and returns the refreshed
// row. An already-DISABLED service errors with status 400 and leaves the
// store untouched. An unknown name errors with status 404.
func (s *Service) ConsoleDisableService(name string) (map[string]any, error) {
	entry, ok := catalogLookup(name)
	if !ok {
		return nil, consoleErr(http.StatusNotFound, fmt.Sprintf(errServiceNotFound, name))
	}
	if st := s.getServiceState(s.project, name); st != stateEnabled {
		return nil, consoleErr(http.StatusBadRequest, fmt.Sprintf("Service %s is not enabled.", name))
	}
	if err := s.putServiceState(s.project, name, stateDisabled); err != nil {
		return nil, storeErr(err)
	}
	return consoleRow(entry, stateDisabled), nil
}
