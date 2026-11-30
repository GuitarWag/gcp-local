Added minor
- **KMS crypto key versions.** The kms service serves the CryptoKeyVersion
  surface: create, list, get, patch (state only), destroy and restore, plus
  asymmetricSign, asymmetricDecrypt and getPublicKey on versions. EC
  (P-256/P-384), RSA (PKCS1 sign, OAEP decrypt) and Ed25519 versions carry
  real key material generated with the Go standard library, so signatures
  verify and decryption round-trips with the real client libraries. Requests
  accept enum fields as names or proto numbers, and crc32c integrity fields
  use decimal int64 strings, matching the real API. Closes #224.
