package gcplocaltest

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"hash/crc32"
	"net/http"
	"strings"
	"testing"

	kms "cloud.google.com/go/kms/apiv1"
	"cloud.google.com/go/kms/apiv1/kmspb"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

const kmsLocation = "us-central1"

// newKMSClient opens the KMS REST client: the service has no gRPC surface,
// and the client appends the /v1 prefix to the host-root endpoint itself.
func newKMSClient(t *testing.T, em *testutil.Emulator) *kms.KeyManagementClient {
	t.Helper()
	client, err := kms.NewKeyManagementRESTClient(context.Background(),
		option.WithoutAuthentication(),
		option.WithEndpoint("http://"+em.Host),
	)
	if err != nil {
		t.Fatalf("kms rest client: %v", err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}

func kmsParent(client *kms.KeyManagementClient) string {
	return fmt.Sprintf("projects/%s/locations/%s", project, kmsLocation)
}

// kmsSetup creates a key ring plus one crypto key per purpose.
func kmsSetup(t *testing.T, ctx context.Context, client *kms.KeyManagementClient) (signKey, decryptKey, macKey string) {
	t.Helper()
	parent := kmsParent(client)
	ring, err := client.CreateKeyRing(ctx, &kmspb.CreateKeyRingRequest{
		Parent:    parent,
		KeyRingId: "sdk-ring",
	})
	if err != nil {
		t.Fatalf("CreateKeyRing: %v", err)
	}
	createKey := func(purpose kmspb.CryptoKey_CryptoKeyPurpose, keyId string) string {
		t.Helper()
		key, err := client.CreateCryptoKey(ctx, &kmspb.CreateCryptoKeyRequest{
			Parent:      ring.Name,
			CryptoKeyId: keyId,
			CryptoKey:   &kmspb.CryptoKey{Purpose: purpose},
		})
		if err != nil {
			t.Fatalf("CreateCryptoKey %s: %v", keyId, err)
		}
		return key.Name
	}
	signKey = createKey(kmspb.CryptoKey_ASYMMETRIC_SIGN, "sdk-sign")
	decryptKey = createKey(kmspb.CryptoKey_ASYMMETRIC_DECRYPT, "sdk-decrypt")
	macKey = createKey(kmspb.CryptoKey_MAC, "sdk-mac")
	return signKey, decryptKey, macKey
}

func kmsCreateVersion(t *testing.T, ctx context.Context, client *kms.KeyManagementClient, parent string, algorithm kmspb.CryptoKeyVersion_CryptoKeyVersionAlgorithm) *kmspb.CryptoKeyVersion {
	t.Helper()
	version, err := client.CreateCryptoKeyVersion(ctx, &kmspb.CreateCryptoKeyVersionRequest{
		Parent:           parent,
		CryptoKeyVersion: &kmspb.CryptoKeyVersion{Algorithm: algorithm},
	})
	if err != nil {
		t.Fatalf("CreateCryptoKeyVersion %v: %v", algorithm, err)
	}
	return version
}

// kmsRest performs one raw REST call and returns the status code; request
// error branches are cheaper to exercise over REST than via the SDK.
func kmsRest(t *testing.T, em *testutil.Emulator, method, path, body string) int {
	t.Helper()
	req, _ := http.NewRequest(method, em.URL("/v1/"+path), strings.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestKMSVersionsCreateListGet(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	client := newKMSClient(t, em)
	signKey, _, _ := kmsSetup(t, ctx, client)

	v1 := kmsCreateVersion(t, ctx, client, signKey, kmspb.CryptoKeyVersion_EC_SIGN_P256_SHA256)
	if v1.State != kmspb.CryptoKeyVersion_ENABLED {
		t.Errorf("new version state = %v, want ENABLED", v1.State)
	}
	if v1.Algorithm != kmspb.CryptoKeyVersion_EC_SIGN_P256_SHA256 {
		t.Errorf("new version algorithm = %v, want EC_SIGN_P256_SHA256", v1.Algorithm)
	}
	v2 := kmsCreateVersion(t, ctx, client, signKey, kmspb.CryptoKeyVersion_EC_SIGN_P256_SHA256)
	// Versions past ten expose string-vs-numeric order.
	want := []string{v1.Name, v2.Name}
	for len(want) < 11 {
		want = append(want, kmsCreateVersion(t, ctx, client, signKey, kmspb.CryptoKeyVersion_EC_SIGN_P256_SHA256).Name)
	}

	it := client.ListCryptoKeyVersions(ctx, &kmspb.ListCryptoKeyVersionsRequest{Parent: signKey})
	var names []string
	for v, err := it.Next(); err != iterator.Done; v, err = it.Next() {
		if err != nil {
			t.Fatalf("ListCryptoKeyVersions: %v", err)
		}
		names = append(names, v.Name)
	}
	if len(names) != len(want) {
		t.Fatalf("list returned %d versions, want %d: %v", len(names), len(want), names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Errorf("list order = %v, want %v", names, want)
			break
		}
	}

	got, err := client.GetCryptoKeyVersion(ctx, &kmspb.GetCryptoKeyVersionRequest{Name: v2.Name})
	if err != nil {
		t.Fatalf("GetCryptoKeyVersion: %v", err)
	}
	if got.Name != v2.Name || got.State != kmspb.CryptoKeyVersion_ENABLED {
		t.Errorf("GetCryptoKeyVersion = %s state %v, want %s ENABLED", got.Name, got.State, v2.Name)
	}
}

func TestKMSVersionsCryptoOperations(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	client := newKMSClient(t, em)
	signKey, decryptKey, macKey := kmsSetup(t, ctx, client)

	// EC sign over the digest path, verified against the returned PEM.
	version := kmsCreateVersion(t, ctx, client, signKey, kmspb.CryptoKeyVersion_EC_SIGN_P256_SHA256)
	digest := sha256.Sum256([]byte("message to sign"))
	signResp, err := client.AsymmetricSign(ctx, &kmspb.AsymmetricSignRequest{
		Name:   version.Name,
		Digest: &kmspb.Digest{Digest: &kmspb.Digest_Sha256{Sha256: digest[:]}},
	})
	if err != nil {
		t.Fatalf("AsymmetricSign: %v", err)
	}
	if len(signResp.Signature) == 0 {
		t.Fatal("AsymmetricSign returned an empty signature")
	}
	pubKey, err := client.GetPublicKey(ctx, &kmspb.GetPublicKeyRequest{Name: version.Name})
	if err != nil {
		t.Fatalf("GetPublicKey: %v", err)
	}
	if pubKey.Algorithm != kmspb.CryptoKeyVersion_EC_SIGN_P256_SHA256 {
		t.Errorf("public key algorithm = %v, want EC_SIGN_P256_SHA256", pubKey.Algorithm)
	}
	if !verifyECDSASignature(t, pubKey.Pem, digest[:], signResp.Signature) {
		t.Error("signature does not verify against the public key PEM")
	}

	// Raw-data signing must produce a signature too.
	if _, err = client.AsymmetricSign(ctx, &kmspb.AsymmetricSignRequest{
		Name: version.Name,
		Data: []byte("raw message"),
	}); err != nil {
		t.Fatalf("AsymmetricSign with data: %v", err)
	}

	// RSA OAEP decrypt round-trip against the emulator's public key.
	decVersion := kmsCreateVersion(t, ctx, client, decryptKey, kmspb.CryptoKeyVersion_RSA_DECRYPT_OAEP_4096_SHA256)
	decPub, err := client.GetPublicKey(ctx, &kmspb.GetPublicKeyRequest{Name: decVersion.Name})
	if err != nil {
		t.Fatalf("GetPublicKey: %v", err)
	}
	plaintext := []byte("secret payload")
	ciphertext := encryptOAEP(t, decPub.Pem, plaintext)
	decryptResp, err := client.AsymmetricDecrypt(ctx, &kmspb.AsymmetricDecryptRequest{
		Name:       decVersion.Name,
		Ciphertext: ciphertext,
	})
	if err != nil {
		t.Fatalf("AsymmetricDecrypt: %v", err)
	}
	if string(decryptResp.Plaintext) != string(plaintext) {
		t.Errorf("AsymmetricDecrypt plaintext = %q, want %q", decryptResp.Plaintext, plaintext)
	}

	// MAC sign and verify, including the tampered-tag outcome.
	macVersion := kmsCreateVersion(t, ctx, client, macKey, kmspb.CryptoKeyVersion_HMAC_SHA256)
	data := []byte("mac payload")
	macResp, err := client.MacSign(ctx, &kmspb.MacSignRequest{Name: macVersion.Name, Data: data})
	if err != nil {
		t.Fatalf("MacSign: %v", err)
	}
	if len(macResp.Mac) == 0 {
		t.Fatal("MacSign returned an empty mac")
	}
	verifyResp, err := client.MacVerify(ctx, &kmspb.MacVerifyRequest{
		Name: macVersion.Name,
		Data: data,
		Mac:  macResp.Mac,
	})
	if err != nil {
		t.Fatalf("MacVerify: %v", err)
	}
	if !verifyResp.Success {
		t.Error("MacVerify success = false, want true for a matching mac")
	}
	tampered := append([]byte(nil), macResp.Mac...)
	tampered[0] ^= 0xff
	tamperResp, err := client.MacVerify(ctx, &kmspb.MacVerifyRequest{
		Name: macVersion.Name,
		Data: data,
		Mac:  tampered,
	})
	if err != nil {
		t.Fatalf("MacVerify tampered: %v", err)
	}
	if tamperResp.Success {
		t.Error("MacVerify success = true, want false for a tampered mac")
	}

	// Destroy and restore lifecycle, with crypto disabled while destroyed.
	deadVersion := kmsCreateVersion(t, ctx, client, signKey, kmspb.CryptoKeyVersion_EC_SIGN_P256_SHA256)
	destroyed, err := client.DestroyCryptoKeyVersion(ctx, &kmspb.DestroyCryptoKeyVersionRequest{Name: deadVersion.Name})
	if err != nil {
		t.Fatalf("DestroyCryptoKeyVersion: %v", err)
	}
	if destroyed.State != kmspb.CryptoKeyVersion_DESTROY_SCHEDULED {
		t.Errorf("destroyed state = %v, want DESTROY_SCHEDULED", destroyed.State)
	}
	if destroyed.DestroyTime == nil {
		t.Error("destroyed version has no destroyTime")
	}
	if _, err = client.AsymmetricSign(ctx, &kmspb.AsymmetricSignRequest{
		Name: deadVersion.Name,
		Data: []byte("no signing after destroy"),
	}); err == nil {
		t.Error("AsymmetricSign on a DESTROY_SCHEDULED version succeeded, want error")
	}
	restored, err := client.RestoreCryptoKeyVersion(ctx, &kmspb.RestoreCryptoKeyVersionRequest{Name: deadVersion.Name})
	if err != nil {
		t.Fatalf("RestoreCryptoKeyVersion: %v", err)
	}
	if restored.State != kmspb.CryptoKeyVersion_DISABLED {
		t.Errorf("restored state = %v, want DISABLED", restored.State)
	}
	if restored.DestroyTime != nil {
		t.Error("restored version still has a destroyTime")
	}
}

// verifyECDSASignature checks an ASN.1 DER ECDSA signature over a digest
// against a PEM-encoded SubjectPublicKeyInfo public key.
func verifyECDSASignature(t *testing.T, pemStr string, digest, signature []byte) bool {
	t.Helper()
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		t.Fatal("public key PEM did not decode")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatalf("ParsePKIXPublicKey: %v", err)
	}
	pub, ok := parsed.(*ecdsa.PublicKey)
	if !ok {
		t.Fatal("public key PEM is not an ECDSA key")
	}
	return ecdsa.VerifyASN1(pub, digest, signature)
}

// encryptOAEP encrypts plaintext with RSA-OAEP-SHA256 against a PEM RSA key.
func encryptOAEP(t *testing.T, pemStr string, plaintext []byte) []byte {
	t.Helper()
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		t.Fatal("public key PEM did not decode")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatalf("ParsePKIXPublicKey: %v", err)
	}
	pub, ok := parsed.(*rsa.PublicKey)
	if !ok {
		t.Fatal("public key PEM is not an RSA key")
	}
	ciphertext, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, pub, plaintext, nil)
	if err != nil {
		t.Fatalf("EncryptOAEP: %v", err)
	}
	return ciphertext
}

// TestKMSVersionsDigestCrc32c verifies the digestCrc32c integrity check on
// AsymmetricSign and the GetPublicKey response name shape.
func TestKMSVersionsDigestCrc32c(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	client := newKMSClient(t, em)
	signKey, _, _ := kmsSetup(t, ctx, client)
	version := kmsCreateVersion(t, ctx, client, signKey, kmspb.CryptoKeyVersion_EC_SIGN_P256_SHA256)

	digest := sha256.Sum256([]byte("message to sign"))
	crc := uint64(crc32.Checksum(digest[:], crc32.MakeTable(crc32.Castagnoli)))
	digestField := &kmspb.Digest{Digest: &kmspb.Digest_Sha256{Sha256: digest[:]}}

	_, err := client.AsymmetricSign(ctx, &kmspb.AsymmetricSignRequest{
		Name:         version.Name,
		Digest:       digestField,
		DigestCrc32C: wrapperspb.Int64(int64(crc + 1)),
	})
	if err == nil {
		t.Error("AsymmetricSign with a wrong digestCrc32c succeeded, want error")
	}

	signResp, err := client.AsymmetricSign(ctx, &kmspb.AsymmetricSignRequest{
		Name:         version.Name,
		Digest:       digestField,
		DigestCrc32C: wrapperspb.Int64(int64(crc)),
	})
	if err != nil {
		t.Fatalf("AsymmetricSign with the correct digestCrc32c: %v", err)
	}
	if len(signResp.Signature) == 0 {
		t.Error("AsymmetricSign returned an empty signature")
	}

	pub, err := client.GetPublicKey(ctx, &kmspb.GetPublicKeyRequest{Name: version.Name})
	if err != nil {
		t.Fatalf("GetPublicKey: %v", err)
	}
	if pub.Name != version.Name+"/publicKey" {
		t.Errorf("public key name = %q, want %q", pub.Name, version.Name+"/publicKey")
	}
}

// TestKMSVersionsRequestErrors exercises request-validation and not-found
// branches of the version surface over raw REST.
func TestKMSVersionsRequestErrors(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	client := newKMSClient(t, em)
	signKey, decryptKey, macKey := kmsSetup(t, ctx, client)
	v1 := kmsCreateVersion(t, ctx, client, signKey, kmspb.CryptoKeyVersion_EC_SIGN_P256_SHA256).Name
	decV := kmsCreateVersion(t, ctx, client, decryptKey, kmspb.CryptoKeyVersion_RSA_DECRYPT_OAEP_2048_SHA256).Name
	macV := kmsCreateVersion(t, ctx, client, macKey, kmspb.CryptoKeyVersion_HMAC_SHA256).Name
	pssV := kmsCreateVersion(t, ctx, client, signKey, kmspb.CryptoKeyVersion_RSA_SIGN_PKCS1_2048_SHA256).Name
	edV := kmsCreateVersion(t, ctx, client, signKey, kmspb.CryptoKeyVersion_EC_SIGN_ED25519).Name
	deadV := kmsCreateVersion(t, ctx, client, signKey, kmspb.CryptoKeyVersion_EC_SIGN_P256_SHA256).Name
	ring := kmsParent(client) + "/keyRings/sdk-ring"
	kmsRest(t, em, "POST", ring+"/cryptoKeys?cryptoKeyId=err-sym", `{"purpose":"ENCRYPT_DECRYPT"}`)
	kmsRest(t, em, "POST", deadV+":destroy", "")
	kmsRest(t, em, "PATCH", macV+"?updateMask=state", `{"state":"DISABLED"}`)

	for _, tc := range []struct {
		m, p, b string
		want    int
	}{
		{"PATCH", macV + "?updateMask=state", `{"state":"ENABLED"}`, 200},
		{"PATCH", v1, `{"state":"ENABLED"}`, 400},
		{"PATCH", v1 + "?updateMask=state", `{"state":"DESTROYED"}`, 400},
		{"PATCH", v1 + "?updateMask=state", `{"state":9}`, 400},
		{"PATCH", v1 + "?updateMask=state", `{`, 400},
		{"PATCH", deadV + "?updateMask=state", `{"state":"ENABLED"}`, 400},
		{"PATCH", signKey + "/cryptoKeyVersions/99?updateMask=state", `{"state":"ENABLED"}`, 404},
		{"POST", deadV + ":destroy", "", 400},
		{"POST", v1 + ":restore", "", 400},
		{"GET", signKey + "/cryptoKeyVersions/99", "", 404},
		{"POST", signKey + "/cryptoKeyVersions", `{"algorithm":"NOPE"}`, 400},
		{"POST", signKey + "/cryptoKeyVersions", `{"algorithm":99}`, 400},
		{"POST", signKey + "/cryptoKeyVersions", `{"algorithm":true}`, 400},
		{"POST", signKey + "/cryptoKeyVersions", `{"algorithm":"HMAC_SHA256"}`, 400},
		{"POST", signKey + "/cryptoKeyVersions", `{"algorithm":"EC_SIGN_P256_SHA256","protectionLevel":"HSM"}`, 400},
		{"PUT", signKey + "/cryptoKeyVersions", "", 405},
		{"POST", v1 + ":macSign", `{"data":"aGk="}`, 400},
		{"POST", v1 + ":macVerify", `{"data":"aGk=","mac":"aGk="}`, 400},
		{"POST", macV + ":macSign", `{"data":"aGk=","dataCrc32c":"1"}`, 400},
		{"POST", macV + ":macSign", `{"data":"!!"}`, 400},
		{"POST", macV + ":macVerify", `{"data":"aGk=","mac":"!!"}`, 400},
		{"GET", macV + "/publicKey", "", 400},
		{"POST", v1 + ":asymmetricSign", `{"data":"aGk=","dataCrc32c":"1"}`, 400},
		{"POST", v1 + ":asymmetricSign", `{"data":"!!"}`, 400},
		{"POST", v1 + ":asymmetricSign", `{"data":"aGk=","digest":{"sha256":"aGk="}}`, 400},
		{"POST", pssV + ":asymmetricSign", `{"digest":{"sha256":"AAAAAAAAAAAAAAAAAAAAAA=="}}`, 400},
		{"POST", edV + ":asymmetricSign", `{"digest":{"sha256":"aGk="}}`, 400},
		{"POST", v1 + ":asymmetricSign", `{"digest":{"sha512":"aGk="}}`, 400},
		{"POST", v1 + ":asymmetricSign", `{"digest":{"sha256":"aGk=","sha384":"aGk="}}`, 400},
		{"POST", v1 + ":asymmetricDecrypt", `{"ciphertext":"aGk="}`, 400},
		{"POST", decV + ":asymmetricDecrypt", `{"ciphertext":"!!"}`, 400},
		{"POST", decV + ":asymmetricDecrypt", `{"ciphertext":"aGk=","ciphertextCrc32c":"1"}`, 400},
		{"POST", decV + ":asymmetricDecrypt", `{"ciphertext":"aGk="}`, 400},
		{"POST", ring + "/cryptoKeys/err-sym" + ":encrypt", `{"plaintext":"!!"}`, 400},
		{"POST", ring + "/cryptoKeys/err-sym" + ":decrypt", `{"ciphertext":"aGk="}`, 400},
		{"POST", ring + "/cryptoKeys/nope:encrypt", `{"plaintext":"aGk="}`, 404},
		{"POST", kmsParent(client) + "/keyRings?keyRingId=sdk-ring", "", 409},
		{"POST", ring + "/cryptoKeys?cryptoKeyId=err-sym", `{"purpose":"ENCRYPT_DECRYPT"}`, 409},
	} {
		if got := kmsRest(t, em, tc.m, tc.p, tc.b); got != tc.want {
			t.Errorf("%s %s = %d, want %d", tc.m, tc.p, got, tc.want)
		}
	}
}
