package kms

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"hash"
	"net/http"
)

// publicKey handles GET .../cryptoKeyVersions/{n}/publicKey.
func (s *Service) publicKey(w http.ResponseWriter, r *http.Request, parent, n string) {
	if r.Method != http.MethodGet {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	st, err := s.loadVersion(parent, n)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "cryptoKeyVersion not found")
		return
	}
	if st.PrivatePEM == "" {
		s.writeErr(w, http.StatusBadRequest, "publicKey is available only for asymmetric versions")
		return
	}
	priv, err := decodePrivateKey(st.PrivatePEM)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	pub, err := publicKeyOf(priv)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	s.writeJSON(w, http.StatusOK, publicKeyResponse{
		Name:            st.Name + "/publicKey",
		Algorithm:       st.Algorithm,
		ProtectionLevel: st.ProtectionLevel,
		Pem:             string(pemBytes),
		PemCrc32c:       crc32c(pemBytes),
	})
}

type publicKeyResponse struct {
	Name            string `json:"name"`
	Algorithm       string `json:"algorithm"`
	ProtectionLevel string `json:"protectionLevel"`
	Pem             string `json:"pem"`
	PemCrc32c       string `json:"pemCrc32c"`
}

// publicKeyOf unwraps the exported public key from a parsed private key.
// A bare ed25519.PrivateKey needs an explicit cast; the typed wrappers
// carry their own Public method.
func publicKeyOf(priv crypto.PrivateKey) (crypto.PublicKey, error) {
	switch key := priv.(type) {
	case *ecdsa.PrivateKey:
		return &key.PublicKey, nil
	case *rsa.PrivateKey:
		return &key.PublicKey, nil
	case ed25519.PrivateKey:
		return key.Public(), nil
	}
	return nil, errors.New("unsupported key type")
}

func decodePrivateKey(pemB64 string) (crypto.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(pemB64)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("invalid key material")
	}
	return x509.ParsePKCS8PrivateKey(block.Bytes)
}

// asymmetricSign implements AsymmetricSign. Exactly one of data and digest
// must be set, and the digest must match the algorithm's hash.
func (s *Service) asymmetricSign(w http.ResponseWriter, r *http.Request, parent, n string) {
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
	if !ok || info.purpose != "ASYMMETRIC_SIGN" {
		s.writeErr(w, http.StatusBadRequest, "algorithm not supported for signing")
		return
	}
	if st.State != stateEnabled {
		s.writeErr(w, http.StatusBadRequest, "version not ENABLED")
		return
	}
	var body struct {
		Data         *string `json:"data"`
		DataCrc32c   string  `json:"dataCrc32c"`
		Digest       *digest `json:"digest"`
		DigestCrc32c string  `json:"digestCrc32c"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if (body.Data == nil) == (body.Digest == nil) {
		s.writeErr(w, http.StatusBadRequest, "exactly one of data or digest must be provided")
		return
	}
	if body.Data != nil {
		raw, err := base64.StdEncoding.DecodeString(*body.Data)
		if err != nil {
			s.writeErr(w, http.StatusBadRequest, "data not base64")
			return
		}
		if !checkCRC32C(body.DataCrc32c, raw) {
			s.writeErr(w, http.StatusBadRequest, "dataCrc32c mismatch")
			return
		}
	}
	if body.Digest != nil {
		digBytes, err := decodeDigest(body.Digest, info.digestField)
		if err != nil {
			s.writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if !checkCRC32C(body.DigestCrc32c, digBytes) {
			s.writeErr(w, http.StatusBadRequest, "digestCrc32c mismatch")
			return
		}
	}
	priv, err := decodePrivateKey(st.PrivatePEM)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	signature, err := signAsymmetric(priv, info, body.Data, body.Digest)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, asymmetricSignResponse{
		Name:            st.Name,
		ProtectionLevel: st.ProtectionLevel,
		Signature:       base64.StdEncoding.EncodeToString(signature),
		SignatureCrc32c: crc32c(signature),
	})
}

// signAsymmetric produces the signature for raw data or a caller-supplied
// digest. The Ed25519 branch signs raw data only: the real API rejects a
// digest request for Ed25519 because the algorithm hashes internally.
func signAsymmetric(priv crypto.PrivateKey, info algorithmInfo, dataB64 *string, dig *digest) ([]byte, error) {
	if dataB64 != nil {
		data, err := base64.StdEncoding.DecodeString(*dataB64)
		if err != nil {
			return nil, errors.New("data not base64")
		}
		switch key := priv.(type) {
		case *ecdsa.PrivateKey:
			return ecdsa.SignASN1(rand.Reader, key, hashDigest(info.hash, data))
		case ed25519.PrivateKey:
			return ed25519.Sign(key, data), nil
		case *rsa.PrivateKey:
			return rsa.SignPKCS1v15(rand.Reader, key, hashAlgo(info.hash), hashDigest(info.hash, data))
		}
		return nil, errors.New("unsupported key type")
	}
	digestBytes, err := decodeDigest(dig, info.digestField)
	if err != nil {
		return nil, err
	}
	switch key := priv.(type) {
	case *ecdsa.PrivateKey:
		// The digest path hashes nothing: the caller's digest is the
		// prehashed input, so SignASN1 receives it directly.
		return ecdsa.SignASN1(rand.Reader, key, digestBytes)
	case ed25519.PrivateKey:
		return nil, errors.New("digest not supported for Ed25519")
	case *rsa.PrivateKey:
		return rsa.SignPKCS1v15(rand.Reader, key, hashAlgo(info.hash), digestBytes)
	}
	return nil, errors.New("unsupported key type")
}

type digest struct {
	Sha256 *string `json:"sha256"`
	Sha384 *string `json:"sha384"`
	Sha512 *string `json:"sha512"`
}

type asymmetricSignResponse struct {
	Name            string `json:"name"`
	ProtectionLevel string `json:"protectionLevel"`
	Signature       string `json:"signature"`
	SignatureCrc32c string `json:"signatureCrc32c"`
}

// decodeDigest decodes the Digest field named by want. Other set fields or a
// missing field are request errors.
func decodeDigest(d *digest, want string) ([]byte, error) {
	var raw *string
	switch want {
	case "sha256":
		raw = d.Sha256
	case "sha384":
		raw = d.Sha384
	case "sha512":
		raw = d.Sha512
	}
	if raw == nil {
		return nil, errors.New("digest does not match the algorithm hash")
	}
	for _, other := range []*string{d.Sha256, d.Sha384, d.Sha512} {
		if other != nil && other != raw {
			return nil, errors.New("multiple digest fields set")
		}
	}
	b, err := base64.StdEncoding.DecodeString(*raw)
	if err != nil {
		return nil, errors.New("digest not base64")
	}
	return b, nil
}

// hashDigest hashes data with the SHA variant the algorithm names.
func hashDigest(name string, data []byte) []byte {
	switch name {
	case hashSHA256:
		sum := crypto.SHA256.New()
		sum.Write(data)
		return sum.Sum(nil)
	case hashSHA384:
		sum := crypto.SHA384.New()
		sum.Write(data)
		return sum.Sum(nil)
	case hashSHA512:
		sum := crypto.SHA512.New()
		sum.Write(data)
		return sum.Sum(nil)
	case hashSHA1:
		sum := crypto.SHA1.New()
		sum.Write(data)
		return sum.Sum(nil)
	}
	return nil
}

// hashAlgo maps the stored hash name to the crypto.Hash constant that the
// RSA sign and verify functions need.
func hashAlgo(name string) crypto.Hash {
	switch name {
	case hashSHA256:
		return crypto.SHA256
	case hashSHA384:
		return crypto.SHA384
	case hashSHA512:
		return crypto.SHA512
	case hashSHA1:
		return crypto.SHA1
	}
	return crypto.SHA256
}

// asymmetricDecrypt implements AsymmetricDecrypt with OAEP. The OAEP hash is
// the one the algorithm name carries.
func (s *Service) asymmetricDecrypt(w http.ResponseWriter, r *http.Request, parent, n string) {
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
	if !ok || info.purpose != "ASYMMETRIC_DECRYPT" {
		s.writeErr(w, http.StatusBadRequest, "algorithm not supported for decryption")
		return
	}
	if st.State != stateEnabled {
		s.writeErr(w, http.StatusBadRequest, "version not ENABLED")
		return
	}
	var body struct {
		Ciphertext       string `json:"ciphertext"`
		CiphertextCrc32c string `json:"ciphertextCrc32c"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	ct, err := base64.StdEncoding.DecodeString(body.Ciphertext)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, "ciphertext not base64")
		return
	}
	if !checkCRC32C(body.CiphertextCrc32c, ct) {
		s.writeErr(w, http.StatusBadRequest, "ciphertextCrc32c mismatch")
		return
	}
	priv, err := decodePrivateKey(st.PrivatePEM)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	rsaKey, ok := priv.(*rsa.PrivateKey)
	if !ok {
		s.writeErr(w, http.StatusBadRequest, "algorithm not supported for decryption")
		return
	}
	h := oaepHash(info.oaepHash)
	plain, err := rsa.DecryptOAEP(h, rand.Reader, rsaKey, ct, nil)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, "decryption failed")
		return
	}
	s.writeJSON(w, http.StatusOK, asymmetricDecryptResponse{
		ProtectionLevel: st.ProtectionLevel,
		Plaintext:       base64.StdEncoding.EncodeToString(plain),
		PlaintextCrc32c: crc32c(plain),
	})
}

type asymmetricDecryptResponse struct {
	ProtectionLevel string `json:"protectionLevel"`
	Plaintext       string `json:"plaintext"`
	PlaintextCrc32c string `json:"plaintextCrc32c"`
}

// oaepHash returns the hash constructor for the OAEP hash name.
func oaepHash(name string) hash.Hash {
	return hashAlgo(name).New()
}
