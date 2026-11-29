Added minor
- **KMS MAC sign and verify.** The kms service serves macSign and macVerify
  on crypto key versions, with HMAC_SHA256, HMAC_SHA384, HMAC_SHA512,
  HMAC_SHA224 and HMAC_SHA1 versions that hold a generated HMAC secret.
  HMAC_SHA224 tags use the SHA-224 hash and are 28 bytes, matching the real
  API. Closes #299.
