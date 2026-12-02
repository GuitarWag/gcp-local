Changed patch
- **golangci: scoped gosec exclusion for cloudsql sslcerts.go.** The
  sslCerts surface derives `sha1Fingerprint` as the sha1 hex of the cert
  PEM, the X.509 fingerprint the real sqladmin API exposes. sha1
  identifies the synthetic certificate; it is not a security primitive.
  Part of #623. Closes #649.
