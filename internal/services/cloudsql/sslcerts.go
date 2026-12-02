package cloudsql

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/state"
)

const nsSSLCerts = "cloudsql/sslCerts"

const kindSSLCert = "sql#sslCert"

// SslCert is the sqladmin v1beta4 SslCert resource.
type SslCert struct {
	Kind             string `json:"kind"`
	Cert             string `json:"cert"`
	CertSerialNumber string `json:"certSerialNumber"`
	CommonName       string `json:"commonName"`
	CreateTime       string `json:"createTime"`
	ExpirationTime   string `json:"expirationTime"`
	Instance         string `json:"instance"`
	SelfLink         string `json:"selfLink,omitempty"`
	SHA1Fingerprint  string `json:"sha1Fingerprint"`
}

// serverCACertPEM is a static emulator constant, not derived from the input.
const serverCACertPEM = "-----BEGIN CERTIFICATE-----\nRW1vbGVydGVyLWNlcnQtc2VydmVyLWNhLWJ1dGgtZXJpb3Vz\nRW1vbGVydGVyLWNlcnQtc2VydmVyLWNhLWJ1dGgtZXJpb3Vz\nRW1vbGVydGVyLWNlcnQtc2VydmVyLWNhLWJ1dGU=\n-----END CERTIFICATE-----\n"

func sslCertKey(project, instance, fingerprint string) string {
	return fmt.Sprintf("projects/%s/instances/%s/sslCerts/%s", project, instance, fingerprint)
}

func sslCertSelfLink(r *http.Request, project, instance, fingerprint string) string {
	return fmt.Sprintf("%s://%s/sql/v1beta4/projects/%s/instances/%s/sslCerts/%s",
		schemeOf(r), r.Host, project, instance, fingerprint)
}

// syntheticPEM derives a synthetic cert PEM from the seed. The emulator
// never parses the cert, so the content is a deterministic pseudo-random
// block rather than a real X509 certificate.
func syntheticPEM(seed string) string {
	h := sha1.Sum([]byte(seed))
	body := make([]byte, 0, 0)
	cur := h[:]
	for i := 0; i < 6; i++ {
		body = append(body, cur...)
		w := sha1.Sum(append([]byte{byte(i)}, cur...))
		cur = w[:]
	}
	encoded := base64.StdEncoding.EncodeToString(body)
	lines := make([]string, 0, len(encoded)/64+1)
	for i := 0; i < len(encoded); i += 64 {
		end := i + 64
		if end > len(encoded) {
			end = len(encoded)
		}
		lines = append(lines, encoded[i:end])
	}
	return "-----BEGIN CERTIFICATE-----\n" + strings.Join(lines, "\n") + "\n-----END CERTIFICATE-----\n"
}

// serialFromSHA1 derives the serial number as a hex prefix of the sha1.
func serialFromSHA1(fingerprint string) string {
	b, err := hex.DecodeString(fingerprint)
	if err != nil || len(b) < 5 {
		return ""
	}
	return hex.EncodeToString(b[:5])
}

func sha1Fingerprint(pem string) string {
	h := sha1.Sum([]byte(pem))
	return hex.EncodeToString(h[:])
}

// newSslCert builds the synthetic SslCert for a client cert.
func (s *Service) newSslCert(r *http.Request, project, instance, commonName string, now time.Time, ephemeral bool) SslCert {
	pem := syntheticPEM(fmt.Sprintf("%s/%s/%s/%d", project, instance, commonName, now.UnixNano()))
	fingerprint := sha1Fingerprint(pem)
	expiry := now.Add(365 * 24 * time.Hour)
	if ephemeral {
		expiry = now.Add(time.Hour)
	}
	cert := SslCert{
		Kind:             kindSSLCert,
		Cert:             pem,
		CertSerialNumber: serialFromSHA1(fingerprint),
		CommonName:       commonName,
		CreateTime:       now.Format(time.RFC3339),
		ExpirationTime:   expiry.Format(time.RFC3339),
		Instance:         instance,
		SelfLink:         sslCertSelfLink(r, project, instance, fingerprint),
		SHA1Fingerprint:  fingerprint,
	}
	return cert
}

// serverCACert is the static emulator constant CA certificate.
func serverCACert(instance string) SslCert {
	fingerprint := sha1Fingerprint(serverCACertPEM)
	return SslCert{
		Kind:             kindSSLCert,
		Cert:             serverCACertPEM,
		CertSerialNumber: serialFromSHA1(fingerprint),
		CommonName:       "sql-server-ca",
		CreateTime:       "2026-01-01T00:00:00Z",
		ExpirationTime:   "2036-01-01T00:00:00Z",
		Instance:         instance,
		SHA1Fingerprint:  fingerprint,
	}
}

func (s *Service) handleSSLCerts(w http.ResponseWriter, r *http.Request, project, instance, tail string) {
	if !s.instanceExists(project, instance) {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("instance %q not found", instance))
		return
	}
	if tail == "" {
		switch r.Method {
		case http.MethodPost:
			s.insertSSLCert(w, r, project, instance)
		case http.MethodGet:
			s.listSSLCerts(w, project, instance)
		default:
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.getSSLCert(w, project, instance, tail)
	case http.MethodDelete:
		s.deleteSSLCert(w, r, project, instance, tail)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// sslCertsInsertRequest is the body for sslCerts.insert.
type sslCertsInsertRequest struct {
	CommonName string `json:"commonName"`
}

func (s *Service) insertSSLCert(w http.ResponseWriter, r *http.Request, project, instance string) {
	now := time.Now().UTC()
	var body sslCertsInsertRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if body.CommonName == "" {
		writeErr(w, http.StatusBadRequest, "commonName required")
		return
	}
	cert := s.newSslCert(r, project, instance, body.CommonName, now, false)
	key := sslCertKey(project, instance, cert.SHA1Fingerprint)

	s.mu.Lock()
	data, err := json.Marshal(cert)
	if err != nil {
		s.mu.Unlock()
		httpresp.Err(w, http.StatusInternalServerError, "marshal sslCert: "+err.Error())
		return
	}
	if err := s.store.Put(nsSSLCerts, key, data); err != nil {
		s.mu.Unlock()
		httpresp.Err(w, http.StatusInternalServerError, "store sslCert: "+err.Error())
		return
	}
	s.mu.Unlock()

	// operationType is SQL_OPERATION_TYPE_UNSPECIFIED: the real enum has no
	// SSL certificate operation type.
	op := s.newOperation(r, project, opTypeUnspecified, cert.SHA1Fingerprint, cert.SelfLink, now)
	writeJSON(w, http.StatusOK, struct {
		Kind         string        `json:"kind"`
		ClientCert   sslCertDetail `json:"clientCert"`
		ServerCaCert SslCert       `json:"serverCaCert"`
		Operation    Operation     `json:"operation"`
	}{
		Kind: "sql#sslCertsInsert",
		ClientCert: sslCertDetail{
			CertInfo:       cert,
			CertPrivateKey: syntheticPEM("private/" + cert.SHA1Fingerprint),
		},
		ServerCaCert: serverCACert(instance),
		Operation:    op,
	})
}

type sslCertDetail struct {
	CertInfo       SslCert `json:"certInfo"`
	CertPrivateKey string  `json:"certPrivateKey"`
}

func (s *Service) listSSLCerts(w http.ResponseWriter, project, instance string) {
	all, err := s.store.List(nsSSLCerts, fmt.Sprintf("projects/%s/instances/%s/sslCerts/", project, instance))
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "list sslCerts: "+err.Error())
		return
	}
	items := make([]SslCert, 0, len(all))
	for _, v := range all {
		var cert SslCert
		if json.Unmarshal(v, &cert) == nil {
			items = append(items, cert)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].SHA1Fingerprint < items[j].SHA1Fingerprint })
	writeJSON(w, http.StatusOK, struct {
		Kind  string    `json:"kind"`
		Items []SslCert `json:"items"`
	}{Kind: "sql#sslCertsList", Items: items})
}

func (s *Service) getSSLCert(w http.ResponseWriter, project, instance, fingerprint string) {
	data, err := s.store.Get(nsSSLCerts, sslCertKey(project, instance, fingerprint))
	if errors.Is(err, state.ErrNotFound) {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("sslCert %q not found", fingerprint))
		return
	}
	if err != nil {
		httpresp.Err(w, http.StatusInternalServerError, "get sslCert: "+err.Error())
		return
	}
	var cert SslCert
	if json.Unmarshal(data, &cert) != nil {
		httpresp.Err(w, http.StatusInternalServerError, "stored sslCert is corrupt")
		return
	}
	writeJSON(w, http.StatusOK, cert)
}

func (s *Service) deleteSSLCert(w http.ResponseWriter, r *http.Request, project, instance, fingerprint string) {
	now := time.Now().UTC()
	if !s.deleteStored(w, nsSSLCerts, sslCertKey(project, instance, fingerprint), "sslCert", fingerprint) {
		return
	}
	// real enum has no SSL certificate operation type
	writeJSON(w, http.StatusOK, s.newOperation(r, project, opTypeUnspecified, fingerprint, sslCertSelfLink(r, project, instance, fingerprint), now))
}

// ephemeralRequest is the request body for createEphemeral; the emulator
// does not parse or persist it beyond shape validation.
type ephemeralRequest struct {
	AccessToken string `json:"access_token"`
	PublicKey   string `json:"public_key"`
}

// handleCreateEphemeral serves createEphemeral at
// projects/{p}/instances/{i}/createEphemeral. The cert is a synthetic ~1h
// SslCert; it is not persisted and is unreachable through get/list/delete.
func (s *Service) handleCreateEphemeral(w http.ResponseWriter, r *http.Request, project, instance string) {
	if !s.instanceExists(project, instance) {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("instance %q not found", instance))
		return
	}
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body ephemeralRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		// the body is optional for createEphemeral; a malformed body is a 400
		writeErr(w, http.StatusBadRequest, "invalid json body")
		return
	}
	now := time.Now().UTC()
	cert := s.newSslCert(r, project, instance, "ephemeral-"+now.Format("20060102T150405Z"), now, true)
	writeJSON(w, http.StatusOK, cert)
}
