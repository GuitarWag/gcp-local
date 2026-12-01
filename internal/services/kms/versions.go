package kms

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/GuitarWag/gcp-local/internal/httpresp"
)

const (
	nsCryptoKeyVersions = "kms/cryptokeyversions"

	stateEnabled  = "ENABLED"
	stateDisabled = "DISABLED"

	purposeSign    = "ASYMMETRIC_SIGN"
	purposeDecrypt = "ASYMMETRIC_DECRYPT"
	purposeMAC     = "MAC"

	hashSHA256 = "SHA_256"
	hashSHA384 = "SHA_384"
	hashSHA512 = "SHA_512"
	hashSHA1   = "SHA_1"

	digestSHA256 = "sha256"
	digestSHA384 = "sha384"
	digestSHA512 = "sha512"
	digestSHA224 = "sha224"
	digestSHA1   = "sha1"

	protectionSoftware    = "SOFTWARE"
	stateDestroyScheduled = "DESTROY_SCHEDULED"

	defaultPurpose      = "ENCRYPT_DECRYPT"
	errAlgorithmPurpose = "algorithm not supported for purpose"

	destroyDelay = 30 * 24 * time.Hour
)

// algorithmNumbers maps the proto3 enum numbers of CryptoKeyVersionAlgorithm
// to the algorithm names. The REST SDKs send numbers in request bodies.
var algorithmNumbers = map[int64]string{
	5:  "RSA_SIGN_PKCS1_2048_SHA256",
	6:  "RSA_SIGN_PKCS1_3072_SHA256",
	7:  "RSA_SIGN_PKCS1_4096_SHA256",
	16: "RSA_SIGN_PKCS1_4096_SHA512",
	8:  "RSA_DECRYPT_OAEP_2048_SHA256",
	9:  "RSA_DECRYPT_OAEP_3072_SHA256",
	10: "RSA_DECRYPT_OAEP_4096_SHA256",
	17: "RSA_DECRYPT_OAEP_4096_SHA512",
	37: "RSA_DECRYPT_OAEP_2048_SHA1",
	38: "RSA_DECRYPT_OAEP_3072_SHA1",
	39: "RSA_DECRYPT_OAEP_4096_SHA1",
	12: "EC_SIGN_P256_SHA256",
	13: "EC_SIGN_P384_SHA384",
	40: "EC_SIGN_ED25519",
	32: "HMAC_SHA256",
	33: "HMAC_SHA1",
	34: "HMAC_SHA384",
	35: "HMAC_SHA512",
	36: "HMAC_SHA224",
}

// stateNumbers maps the proto3 enum numbers of CryptoKeyVersionState. State
// 0 (unspecified) maps to the empty string so the request error stays the
// same as an absent field.
var stateNumbers = map[int64]string{
	1: stateEnabled,
	2: stateDisabled,
}

// algorithmInfo describes one supported CryptoKeyVersionAlgorithm.
type cryptoKeyVersionStored struct {
	Name            string    `json:"name"`
	State           string    `json:"state"`
	Algorithm       string    `json:"algorithm"`
	ProtectionLevel string    `json:"protectionLevel"`
	Purpose         string    `json:"-"`
	CreateTime      time.Time `json:"createTime"`
	GenerateTime    time.Time `json:"generateTime"`
	DestroyTime     time.Time `json:"destroyTime,omitempty"`

	// Key material. PrivatePEM holds base64 of the PKCS#8 PEM for EC, RSA
	// and Ed25519 versions. HMACSecret holds the raw HMAC key bytes.
	PrivatePEM string `json:"privatePem,omitempty"`
	HMACSecret []byte `json:"hmacSecret,omitempty"`
}

// versionJSON is the wire shape of a CryptoKeyVersion. It exists so the
// zero destroyTime and generateTime never reach the client.
type versionJSON struct {
	Name            string `json:"name"`
	State           string `json:"state"`
	Algorithm       string `json:"algorithm"`
	ProtectionLevel string `json:"protectionLevel"`
	CreateTime      string `json:"createTime"`
	GenerateTime    string `json:"generateTime"`
	DestroyTime     string `json:"destroyTime,omitempty"`
}

func versionName(keyName, n string) string {
	return keyName + "/cryptoKeyVersions/" + n
}

// nextVersionNumber returns the next sequential version number for a key.
// It derives the number from the stored versions, so state persists across
// restarts without a separate counter.
func (s *Service) nextVersionNumber(keyName string) (int, error) {
	prefix := keyName + "/cryptoKeyVersions/"
	all, err := s.store.List(nsCryptoKeyVersions, prefix)
	if err != nil {
		return 0, err
	}
	highest := 0
	for k := range all {
		n, err := strconv.Atoi(strings.TrimPrefix(k, prefix))
		if err != nil || n <= highest {
			continue
		}
		highest = n
	}
	return highest + 1, nil
}

func (s *Service) cryptoKeyVersionCollection(w http.ResponseWriter, r *http.Request, parts []string) {
	keyName := cryptoKeyName(parts[1], parts[3], parts[5], parts[7])
	switch r.Method {
	case http.MethodPost:
		s.createVersion(w, r, keyName)
	case http.MethodGet:
		s.listVersions(w, r, keyName)
	default:
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// createVersion implements CreateCryptoKeyVersion. The parent crypto key
// must exist and must not use the ENCRYPT_DECRYPT purpose.
func (s *Service) createVersion(w http.ResponseWriter, r *http.Request, keyName string) {
	if r.Method != http.MethodPost {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if _, err := s.store.Get(nsCryptoKeys, keyName); err != nil {
		s.writeErr(w, http.StatusNotFound, "cryptoKey not found")
		return
	}
	var raw struct {
		Algorithm       json.RawMessage `json:"algorithm"`
		ProtectionLevel string          `json:"protectionLevel"`
	}
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	info, reqErr := s.checkVersionRequest(keyName, raw.Algorithm, raw.ProtectionLevel)
	if reqErr != nil {
		s.writeErr(w, reqErr.status, reqErr.msg)
		return
	}
	n, err := s.nextVersionNumber(keyName)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	now := time.Now().UTC()
	stored := cryptoKeyVersionStored{
		Name:            versionName(keyName, strconv.Itoa(n)),
		State:           stateEnabled,
		Algorithm:       info.name,
		ProtectionLevel: info.protectionLevel,
		Purpose:         info.purpose,
		CreateTime:      now,
		GenerateTime:    now,
	}
	switch info.purpose {
	case purposeSign, purposeDecrypt:
		pemStr, err := generatePrivateKeyPEM(info.algorithmInfo)
		if err != nil {
			s.writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		stored.PrivatePEM = pemStr
	case purposeMAC:
		secret := make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			s.writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		stored.HMACSecret = secret
	}
	data, _ := json.Marshal(stored)
	if err := s.store.Put(nsCryptoKeyVersions, stored.Name, data); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, versionResource(stored))
}

// versionRequestError carries a rejected create request outcome. It exists
// beside error so the caller can map the outcome to a status code without a
// type switch.
type versionRequestError struct {
	status int
	msg    string
}

func (e *versionRequestError) Error() string { return e.msg }

// versionRequestInfo carries the validated fields of a create request.
type versionRequestInfo struct {
	algorithmInfo
	name            string
	protectionLevel string
	purpose         string
}

// checkVersionRequest validates the algorithm, protection level and parent
// key purpose of a CreateCryptoKeyVersion request.
func (s *Service) checkVersionRequest(keyName string, algorithmRaw json.RawMessage, protectionLevel string) (versionRequestInfo, *versionRequestError) {
	algorithm, ok := decodeEnum(algorithmRaw, algorithmNumbers)
	if !ok {
		return versionRequestInfo{}, &versionRequestError{http.StatusBadRequest, errAlgorithmPurpose}
	}
	info, ok := algorithms[algorithm]
	if !ok {
		return versionRequestInfo{}, &versionRequestError{http.StatusBadRequest, errAlgorithmPurpose}
	}
	if protectionLevel == "" {
		protectionLevel = protectionSoftware
	}
	if protectionLevel != info.protection {
		return versionRequestInfo{}, &versionRequestError{http.StatusBadRequest, "protectionLevel not valid for algorithm"}
	}
	keySt, err := s.loadStoredKey(keyName)
	if err != nil {
		return versionRequestInfo{}, &versionRequestError{http.StatusNotFound, "cryptoKey not found"}
	}
	if keySt.Purpose != info.purpose {
		return versionRequestInfo{}, &versionRequestError{http.StatusBadRequest, errAlgorithmPurpose}
	}
	return versionRequestInfo{
		algorithmInfo:   info,
		name:            algorithm,
		protectionLevel: protectionLevel,
		purpose:         keySt.Purpose,
	}, nil
}

func generatePrivateKeyPEM(info algorithmInfo) (string, error) {
	var key any
	var err error
	switch {
	case info.ecCurve != nil:
		key, err = ecdsa.GenerateKey(info.ecCurve, rand.Reader)
	case info.rsaBits > 0:
		key, err = rsa.GenerateKey(rand.Reader, info.rsaBits)
	case info.purpose == purposeSign:
		// The only remaining sign algorithm is Ed25519.
		_, key, err = ed25519.GenerateKey(rand.Reader)
	default:
		return "", fmt.Errorf("unsupported algorithm %q", info.purpose)
	}
	if err != nil {
		return "", err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", err
	}
	pemStr := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	return base64.StdEncoding.EncodeToString([]byte(pemStr)), nil
}

func (s *Service) listVersions(w http.ResponseWriter, r *http.Request, keyName string) {
	if r.Method != http.MethodGet {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	prefix := keyName + "/cryptoKeyVersions/"
	all, err := s.store.List(nsCryptoKeyVersions, prefix)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	versions := []versionJSON{}
	for _, v := range all {
		var st cryptoKeyVersionStored
		if json.Unmarshal(v, &st) != nil {
			continue
		}
		versions = append(versions, versionResource(st))
	}
	sort.Slice(versions, func(i, j int) bool {
		a, aerr := strconv.Atoi(strings.TrimPrefix(versions[i].Name, prefix))
		b, berr := strconv.Atoi(strings.TrimPrefix(versions[j].Name, prefix))
		if aerr == nil && berr == nil {
			return a < b
		}
		return versions[i].Name < versions[j].Name
	})
	s.writeJSON(w, http.StatusOK, struct {
		CryptoKeyVersions []versionJSON `json:"cryptoKeyVersions"`
		TotalSize         int           `json:"totalSize"`
	}{CryptoKeyVersions: versions, TotalSize: len(versions)})
}

// loadVersion fetches one stored version. parent is the full crypto key name.
func (s *Service) loadVersion(parent, n string) (*cryptoKeyVersionStored, error) {
	data, err := s.store.Get(nsCryptoKeyVersions, versionName(parent, n))
	if err != nil {
		return nil, err
	}
	var st cryptoKeyVersionStored
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// versionItem handles GET and PATCH on .../cryptoKeyVersions/{n} and the
// :destroy / :restore / :asymmetricSign / :asymmetricDecrypt / :macSign /
// :macVerify colon verbs.
func (s *Service) versionItem(w http.ResponseWriter, r *http.Request, parts []string) {
	keyPart, action := splitAction(parts[9])
	parent := cryptoKeyName(parts[1], parts[3], parts[5], parts[7])
	switch action {
	case "":
		switch r.Method {
		case http.MethodGet:
			s.getVersion(w, parent, keyPart)
		case http.MethodPatch:
			s.patchVersion(w, r, parent, keyPart)
		default:
			s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	case "destroy":
		s.destroyVersion(w, r, parent, keyPart)
	case "restore":
		s.restoreVersion(w, r, parent, keyPart)
	case "asymmetricSign":
		s.asymmetricSign(w, r, parent, keyPart)
	case "asymmetricDecrypt":
		s.asymmetricDecrypt(w, r, parent, keyPart)
	case "macSign":
		s.macSign(w, r, parent, keyPart)
	case "macVerify":
		s.macVerify(w, r, parent, keyPart)
	default:
		httpresp.Err(w, http.StatusNotFound, "unknown action "+action)
	}
}

func (s *Service) getVersion(w http.ResponseWriter, parent, n string) {
	st, err := s.loadVersion(parent, n)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "cryptoKeyVersion not found")
		return
	}
	s.writeJSON(w, http.StatusOK, versionResource(*st))
}

// patchVersion implements UpdateCryptoKeyVersion. Only the state field is
// updatable and only to ENABLED or DISABLED, as in the real API.
func (s *Service) patchVersion(w http.ResponseWriter, r *http.Request, parent, n string) {
	if r.Method != http.MethodPatch {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if mask := r.URL.Query().Get("updateMask"); mask != "state" {
		s.writeErr(w, http.StatusBadRequest, "only the state field can be updated")
		return
	}
	st, err := s.loadVersion(parent, n)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "cryptoKeyVersion not found")
		return
	}
	var raw struct {
		State json.RawMessage `json:"state"`
	}
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	newState, ok := decodeEnum(raw.State, stateNumbers)
	if !ok || (newState != stateEnabled && newState != stateDisabled) {
		s.writeErr(w, http.StatusBadRequest, "state can only be ENABLED or DISABLED")
		return
	}
	if st.State != stateEnabled && st.State != stateDisabled {
		s.writeErr(w, http.StatusBadRequest, "only ENABLED or DISABLED versions can be updated")
		return
	}
	st.State = newState
	data, _ := json.Marshal(st)
	if err := s.store.Put(nsCryptoKeyVersions, st.Name, data); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, versionResource(*st))
}

// destroyVersion implements DestroyCryptoKeyVersion. ENABLED and DISABLED
// versions move to DESTROY_SCHEDULED with a destroyTime 30 days out.
func (s *Service) destroyVersion(w http.ResponseWriter, r *http.Request, parent, n string) {
	if r.Method != http.MethodPost {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	st, err := s.loadVersion(parent, n)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "cryptoKeyVersion not found")
		return
	}
	if st.State != stateEnabled && st.State != stateDisabled {
		s.writeErr(w, http.StatusBadRequest, "destroy only allowed on ENABLED or DISABLED versions")
		return
	}
	st.State = stateDestroyScheduled
	st.DestroyTime = time.Now().UTC().Add(destroyDelay)
	data, _ := json.Marshal(st)
	if err := s.store.Put(nsCryptoKeyVersions, st.Name, data); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, versionResource(*st))
}

// restoreVersion implements RestoreCryptoKeyVersion. Only DESTROY_SCHEDULED
// versions can be restored, back to DISABLED with destroyTime cleared.
func (s *Service) restoreVersion(w http.ResponseWriter, r *http.Request, parent, n string) {
	if r.Method != http.MethodPost {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	st, err := s.loadVersion(parent, n)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "cryptoKeyVersion not found")
		return
	}
	if st.State != stateDestroyScheduled {
		s.writeErr(w, http.StatusBadRequest, "restore only allowed on DESTROY_SCHEDULED versions")
		return
	}
	st.State = stateDisabled
	st.DestroyTime = time.Time{}
	data, _ := json.Marshal(st)
	if err := s.store.Put(nsCryptoKeyVersions, st.Name, data); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, versionResource(*st))
}

// versionResource converts a stored version to the wire shape. The zero
// destroyTime stays out of the JSON, as the real API omits the field when
// the version is not scheduled for destruction.
func versionResource(st cryptoKeyVersionStored) versionJSON {
	out := versionJSON{
		Name:            st.Name,
		State:           st.State,
		Algorithm:       st.Algorithm,
		ProtectionLevel: st.ProtectionLevel,
		CreateTime:      st.CreateTime.Format(time.RFC3339Nano),
		GenerateTime:    st.GenerateTime.Format(time.RFC3339Nano),
	}
	if !st.DestroyTime.IsZero() {
		out.DestroyTime = st.DestroyTime.Format(time.RFC3339Nano)
	}
	return out
}
