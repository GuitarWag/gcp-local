package kms

import "crypto/elliptic"

type algorithmInfo struct {
	purpose     string
	protection  string
	hash        string // digest hash for asymmetric algorithms ("" for Ed25519)
	digestField string // Digest field matching hash ("sha256", ...)
	rsaBits     int    // RSA modulus size (0 for non-RSA)
	ecCurve     elliptic.Curve
	hmacHash    string // hash function name for HMAC algorithms
	oaepHash    string // OAEP hash for RSA_DECRYPT_OAEP_* ("" for non-RSA)
}

var algorithms = map[string]algorithmInfo{
	// ASYMMETRIC_SIGN
	"EC_SIGN_P256_SHA256":        {purpose: purposeSign, protection: protectionSoftware, hash: hashSHA256, digestField: digestSHA256, ecCurve: elliptic.P256()},
	"EC_SIGN_P384_SHA384":        {purpose: purposeSign, protection: protectionSoftware, hash: hashSHA384, digestField: digestSHA384, ecCurve: elliptic.P384()},
	"EC_SIGN_ED25519":            {purpose: purposeSign, protection: protectionSoftware, hash: hashSHA256, digestField: digestSHA256},
	"RSA_SIGN_PKCS1_2048_SHA256": {purpose: purposeSign, protection: protectionSoftware, hash: hashSHA256, digestField: digestSHA256, rsaBits: 2048},
	"RSA_SIGN_PKCS1_3072_SHA256": {purpose: purposeSign, protection: protectionSoftware, hash: hashSHA256, digestField: digestSHA256, rsaBits: 3072},
	"RSA_SIGN_PKCS1_4096_SHA256": {purpose: purposeSign, protection: protectionSoftware, hash: hashSHA256, digestField: digestSHA256, rsaBits: 4096},
	"RSA_SIGN_PKCS1_4096_SHA512": {purpose: purposeSign, protection: protectionSoftware, hash: hashSHA512, digestField: digestSHA512, rsaBits: 4096},
	// ASYMMETRIC_DECRYPT
	"RSA_DECRYPT_OAEP_2048_SHA256": {purpose: purposeDecrypt, protection: protectionSoftware, hash: hashSHA256, digestField: digestSHA256, rsaBits: 2048, oaepHash: digestSHA256},
	"RSA_DECRYPT_OAEP_3072_SHA256": {purpose: purposeDecrypt, protection: protectionSoftware, hash: hashSHA256, digestField: digestSHA256, rsaBits: 3072, oaepHash: digestSHA256},
	"RSA_DECRYPT_OAEP_4096_SHA256": {purpose: purposeDecrypt, protection: protectionSoftware, hash: hashSHA256, digestField: digestSHA256, rsaBits: 4096, oaepHash: digestSHA256},
	"RSA_DECRYPT_OAEP_4096_SHA512": {purpose: purposeDecrypt, protection: protectionSoftware, hash: hashSHA512, digestField: digestSHA512, rsaBits: 4096, oaepHash: digestSHA512},
	"RSA_DECRYPT_OAEP_2048_SHA1":   {purpose: purposeDecrypt, protection: protectionSoftware, hash: hashSHA1, digestField: digestSHA256, rsaBits: 2048, oaepHash: digestSHA1},
	"RSA_DECRYPT_OAEP_3072_SHA1":   {purpose: purposeDecrypt, protection: protectionSoftware, hash: hashSHA1, digestField: digestSHA256, rsaBits: 3072, oaepHash: digestSHA1},
	"RSA_DECRYPT_OAEP_4096_SHA1":   {purpose: purposeDecrypt, protection: protectionSoftware, hash: hashSHA1, digestField: digestSHA256, rsaBits: 4096, oaepHash: digestSHA1},
	// MAC
	"HMAC_SHA256": {purpose: purposeMAC, protection: protectionSoftware, hmacHash: digestSHA256},
	"HMAC_SHA384": {purpose: purposeMAC, protection: protectionSoftware, hmacHash: digestSHA384},
	"HMAC_SHA512": {purpose: purposeMAC, protection: protectionSoftware, hmacHash: digestSHA512},
	"HMAC_SHA224": {purpose: purposeMAC, protection: protectionSoftware, hmacHash: digestSHA224},
	"HMAC_SHA1":   {purpose: purposeMAC, protection: protectionSoftware, hmacHash: digestSHA1},
}
