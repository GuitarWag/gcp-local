package gcplocaltest

import (
	"context"
	"testing"

	"cloud.google.com/go/kms/apiv1/kmspb"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

// TestKMSMacHMACSHA224 exercises the HMAC_SHA224 path end to end against the
// real SDK client. The pre-fix emulator signs with SHA-384 and returns a
// 48-byte tag, so this test fails before the fix and passes after it.
func TestKMSMacHMACSHA224(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	client := newKMSClient(t, em)
	_, _, macKey := kmsSetup(t, ctx, client)

	macVersion := kmsCreateVersion(t, ctx, client, macKey, kmspb.CryptoKeyVersion_HMAC_SHA224)
	if macVersion.Algorithm != kmspb.CryptoKeyVersion_HMAC_SHA224 {
		t.Fatalf("version algorithm = %v, want HMAC_SHA224", macVersion.Algorithm)
	}

	data := []byte("hmac-sha224 payload")
	macResp, err := client.MacSign(ctx, &kmspb.MacSignRequest{Name: macVersion.Name, Data: data})
	if err != nil {
		t.Fatalf("MacSign: %v", err)
	}
	// The SDK decodes the wire base64 into macResp.Mac; the tag must be
	// 28 bytes (224 bits).
	if len(macResp.Mac) != 28 {
		t.Errorf("HMAC-SHA224 tag length = %d bytes, want 28", len(macResp.Mac))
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
		t.Error("MacVerify success = false, want true for a matching tag")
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
		t.Error("MacVerify success = true, want false for a tampered tag")
	}
}

// TestKMSMacAlgorithms pins the per-algorithm HMAC hash fix: each HMAC
// algorithm signs with its own hash and returns a tag with the length that
// hash names. The sign/verify paths share the hash, so the round trip alone
// cannot catch a wrong-hash computation; the tag length and the tamper
// check can.
func TestKMSMacAlgorithms(t *testing.T) {
	em := testutil.Start(t)
	ctx := context.Background()
	client := newKMSClient(t, em)
	_, _, macKey := kmsSetup(t, ctx, client)

	cases := []struct {
		name      string
		algorithm kmspb.CryptoKeyVersion_CryptoKeyVersionAlgorithm
		tagBytes  int
	}{
		{"HMAC_SHA256", kmspb.CryptoKeyVersion_HMAC_SHA256, 32},
		{"HMAC_SHA384", kmspb.CryptoKeyVersion_HMAC_SHA384, 48},
		{"HMAC_SHA512", kmspb.CryptoKeyVersion_HMAC_SHA512, 64},
		{"HMAC_SHA224", kmspb.CryptoKeyVersion_HMAC_SHA224, 28},
		{"HMAC_SHA1", kmspb.CryptoKeyVersion_HMAC_SHA1, 20},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			version := kmsCreateVersion(t, ctx, client, macKey, tc.algorithm)
			if version.Algorithm != tc.algorithm {
				t.Fatalf("version algorithm = %v, want %v", version.Algorithm, tc.algorithm)
			}

			data := []byte("hmac payload " + tc.name)
			macResp, err := client.MacSign(ctx, &kmspb.MacSignRequest{Name: version.Name, Data: data})
			if err != nil {
				t.Fatalf("MacSign: %v", err)
			}
			// The SDK decodes the wire base64 into macResp.Mac; the tag
			// length must come from the hash the algorithm names.
			if len(macResp.Mac) != tc.tagBytes {
				t.Errorf("%s tag length = %d bytes, want %d", tc.name, len(macResp.Mac), tc.tagBytes)
			}

			verifyResp, err := client.MacVerify(ctx, &kmspb.MacVerifyRequest{
				Name: version.Name,
				Data: data,
				Mac:  macResp.Mac,
			})
			if err != nil {
				t.Fatalf("MacVerify: %v", err)
			}
			if !verifyResp.Success {
				t.Error("MacVerify success = false, want true for a matching tag")
			}

			tampered := append([]byte(nil), macResp.Mac...)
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
				t.Error("MacVerify success = true, want false for a tampered tag")
			}
		})
	}
}
