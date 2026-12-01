package kms

import (
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"net/http"
)

// macSign implements MacSign over the base64 data in the request body.
func (s *Service) macSign(w http.ResponseWriter, r *http.Request, parent, n string) {
	if r.Method != http.MethodPost {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	st, err := s.loadVersion(parent, n)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "cryptoKeyVersion not found")
		return
	}
	info, ok := algorithms[st.Algorithm]
	if !ok || info.purpose != "MAC" {
		s.writeErr(w, http.StatusBadRequest, "algorithm not supported for MAC")
		return
	}
	if st.State != stateEnabled {
		s.writeErr(w, http.StatusBadRequest, "version not ENABLED")
		return
	}
	var body struct {
		Data       string `json:"data"`
		DataCrc32c string `json:"dataCrc32c"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	data, err := base64.StdEncoding.DecodeString(body.Data)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, "data not base64")
		return
	}
	if !checkCRC32C(body.DataCrc32c, data) {
		s.writeErr(w, http.StatusBadRequest, "dataCrc32c mismatch")
		return
	}
	mac := hmacSum(info.hmacHash, st.HMACSecret, data)
	s.writeJSON(w, http.StatusOK, macSignResponse{
		Name:            st.Name,
		ProtectionLevel: st.ProtectionLevel,
		Mac:             base64.StdEncoding.EncodeToString(mac),
		MacCrc32c:       crc32c(mac),
	})
}

type macSignResponse struct {
	Name            string `json:"name"`
	ProtectionLevel string `json:"protectionLevel"`
	Mac             string `json:"mac"`
	MacCrc32c       string `json:"macCrc32c"`
}

// macVerify implements MacVerify. A wrong tag or tampered data is not an
// error: the response reports success=false with HTTP 200, as the real API.
func (s *Service) macVerify(w http.ResponseWriter, r *http.Request, parent, n string) {
	if r.Method != http.MethodPost {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	st, err := s.loadVersion(parent, n)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "cryptoKeyVersion not found")
		return
	}
	info, ok := algorithms[st.Algorithm]
	if !ok || info.purpose != "MAC" {
		s.writeErr(w, http.StatusBadRequest, "algorithm not supported for MAC")
		return
	}
	if st.State != stateEnabled {
		s.writeErr(w, http.StatusBadRequest, "version not ENABLED")
		return
	}
	var body struct {
		Data       string `json:"data"`
		DataCrc32c string `json:"dataCrc32c"`
		Mac        string `json:"mac"`
		MacCrc32c  string `json:"macCrc32c"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	data, err := base64.StdEncoding.DecodeString(body.Data)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, "data not base64")
		return
	}
	if !checkCRC32C(body.DataCrc32c, data) {
		s.writeErr(w, http.StatusBadRequest, "dataCrc32c mismatch")
		return
	}
	tag, err := base64.StdEncoding.DecodeString(body.Mac)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, "mac not base64")
		return
	}
	if !checkCRC32C(body.MacCrc32c, tag) {
		s.writeErr(w, http.StatusBadRequest, "macCrc32c mismatch")
		return
	}
	want := hmacSum(info.hmacHash, st.HMACSecret, data)
	s.writeJSON(w, http.StatusOK, macVerifyResponse{
		Name:            st.Name,
		ProtectionLevel: st.ProtectionLevel,
		Success:         hmac.Equal(want, tag),
	})
}

type macVerifyResponse struct {
	Name            string `json:"name"`
	ProtectionLevel string `json:"protectionLevel"`
	Success         bool   `json:"success"`
}
