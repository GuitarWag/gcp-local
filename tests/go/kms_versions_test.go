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
	"testing"

	kms "cloud.google.com/go/kms/apiv1"
	"cloud.google.com/go/kms/apiv1/kmspb"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

const kmsLocation = "us-central1"

// newKMSClient opens the KMS REST client against the emulator. The service
// has no gRPC surface, so the tests use the REST transport. The endpoint
// stays at the host root: the client appends the /v1 prefix itself.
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

// kmsSetup creates a key ring plus one crypto key per purpose and returns
// the key names for signing, decrypting and MAC operations.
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

	it := client.ListCryptoKeyVersions(ctx, &kmspb.ListCryptoKeyVersionsRequest{Parent: signKey})
	var names []string
	for {
		version, err := it.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			t.Fatalf("ListCryptoKeyVersions: %v", err)
		}
		names = append(names, version.Name)
	}
	if len(names) != 2 {
		t.Fatalf("list returned %d versions, want 2: %v", len(names), names)
	}
	if names[0] != v1.Name || names[1] != v2.Name {
		t.Errorf("list order = %v, want [%s %s]", names, v1.Name, v2.Name)
	}

	got, err := client.GetCryptoKeyVersion(ctx, &kmspb.GetCryptoKeyVersionRequest{Name: v2.Name})
	if err != nil {
		t.Fatalf("GetCryptoKeyVersion: %v", err)
	}
	if got.Name != v2.Name || got.State != kmspb.CryptoKeyVersion_ENABLED {
		t.Errorf("GetCryptoKeyVersion = %s state %v, want %s ENABLED", got.Name, got.State, v2.Name)
	}
}

func TestKMSVersionsAsymmetricSign(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	client := newKMSClient(t, em)
	signKey, _, _ := kmsSetup(t, ctx, client)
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

	// Verify the signature with the public key so the test checks real
	// crypto, not just a non-empty response.
	verified := verifyECDSASignature(t, pubKey.Pem, digest[:], signResp.Signature)
	if !verified {
		t.Error("signature does not verify against the public key PEM")
	}

	// Raw-data signing must produce the same signature path.
	dataSign, err := client.AsymmetricSign(ctx, &kmspb.AsymmetricSignRequest{
		Name: version.Name,
		Data: []byte("raw message"),
	})
	if err != nil {
		t.Fatalf("AsymmetricSign with data: %v", err)
	}
	if len(dataSign.Signature) == 0 {
		t.Error("AsymmetricSign with data returned an empty signature")
	}
}

func TestKMSVersionsAsymmetricDecrypt(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	client := newKMSClient(t, em)
	_, decryptKey, _ := kmsSetup(t, ctx, client)
	version := kmsCreateVersion(t, ctx, client, decryptKey, kmspb.CryptoKeyVersion_RSA_DECRYPT_OAEP_4096_SHA256)

	pubKey, err := client.GetPublicKey(ctx, &kmspb.GetPublicKeyRequest{Name: version.Name})
	if err != nil {
		t.Fatalf("GetPublicKey: %v", err)
	}
	plaintext := []byte("secret payload")
	ciphertext := encryptOAEP(t, pubKey.Pem, plaintext)

	decryptResp, err := client.AsymmetricDecrypt(ctx, &kmspb.AsymmetricDecryptRequest{
		Name:       version.Name,
		Ciphertext: ciphertext,
	})
	if err != nil {
		t.Fatalf("AsymmetricDecrypt: %v", err)
	}
	if string(decryptResp.Plaintext) != string(plaintext) {
		t.Errorf("AsymmetricDecrypt plaintext = %q, want %q", decryptResp.Plaintext, plaintext)
	}
}

func TestKMSVersionsMacSignVerify(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	client := newKMSClient(t, em)
	_, _, macKey := kmsSetup(t, ctx, client)
	version := kmsCreateVersion(t, ctx, client, macKey, kmspb.CryptoKeyVersion_HMAC_SHA256)

	data := []byte("mac payload")
	signResp, err := client.MacSign(ctx, &kmspb.MacSignRequest{
		Name: version.Name,
		Data: data,
	})
	if err != nil {
		t.Fatalf("MacSign: %v", err)
	}
	if len(signResp.Mac) == 0 {
		t.Fatal("MacSign returned an empty mac")
	}

	verifyResp, err := client.MacVerify(ctx, &kmspb.MacVerifyRequest{
		Name: version.Name,
		Data: data,
		Mac:  signResp.Mac,
	})
	if err != nil {
		t.Fatalf("MacVerify: %v", err)
	}
	if !verifyResp.Success {
		t.Error("MacVerify success = false, want true for a matching mac")
	}

	tampered := append([]byte(nil), signResp.Mac...)
	tampered[0] ^= 0xff
	tamperResp, err := client.MacVerify(ctx, &kmspb.MacVerifyRequest{
		Name: version.Name,
		Data: data,
		Mac:  tampered,
	})
	if err != nil {
		t.Fatalf("MacVerify tampered: %v", err)
	}
	if tamperResp.Success {
		t.Error("MacVerify success = true, want false for a tampered mac")
	}
}

func TestKMSVersionsDestroyRestoreLifecycle(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	client := newKMSClient(t, em)
	signKey, _, _ := kmsSetup(t, ctx, client)
	version := kmsCreateVersion(t, ctx, client, signKey, kmspb.CryptoKeyVersion_EC_SIGN_P256_SHA256)

	destroyed, err := client.DestroyCryptoKeyVersion(ctx, &kmspb.DestroyCryptoKeyVersionRequest{Name: version.Name})
	if err != nil {
		t.Fatalf("DestroyCryptoKeyVersion: %v", err)
	}
	if destroyed.State != kmspb.CryptoKeyVersion_DESTROY_SCHEDULED {
		t.Errorf("destroyed state = %v, want DESTROY_SCHEDULED", destroyed.State)
	}
	if destroyed.DestroyTime == nil {
		t.Error("destroyed version has no destroyTime")
	}

	// A scheduled-for-destruction version cannot serve crypto operations.
	_, err = client.AsymmetricSign(ctx, &kmspb.AsymmetricSignRequest{
		Name: version.Name,
		Data: []byte("no signing after destroy"),
	})
	if err == nil {
		t.Error("AsymmetricSign on a DESTROY_SCHEDULED version succeeded, want error")
	}

	restored, err := client.RestoreCryptoKeyVersion(ctx, &kmspb.RestoreCryptoKeyVersionRequest{Name: version.Name})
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

// pemPublicKey parses a PEM-encoded SubjectPublicKeyInfo block.
func pemPublicKey(t *testing.T, pemStr string) any {
	t.Helper()
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		t.Fatal("public key PEM did not decode")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatalf("ParsePKIXPublicKey: %v", err)
	}
	return key
}

// verifyECDSASignature checks an ASN.1 DER ECDSA signature over a SHA-256
// digest against a PEM-encoded public key.
func verifyECDSASignature(t *testing.T, pemStr string, digest, signature []byte) bool {
	t.Helper()
	pub, ok := pemPublicKey(t, pemStr).(*ecdsa.PublicKey)
	if !ok {
		t.Fatal("public key PEM is not an ECDSA key")
	}
	return ecdsa.VerifyASN1(pub, digest, signature)
}

// encryptOAEP encrypts plaintext with RSA-OAEP-SHA256 against a PEM-encoded
// public key.
func encryptOAEP(t *testing.T, pemStr string, plaintext []byte) []byte {
	t.Helper()
	pub, ok := pemPublicKey(t, pemStr).(*rsa.PublicKey)
	if !ok {
		t.Fatal("public key PEM is not an RSA key")
	}
	ciphertext, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, pub, plaintext, nil)
	if err != nil {
		t.Fatalf("EncryptOAEP: %v", err)
	}
	return ciphertext
}
