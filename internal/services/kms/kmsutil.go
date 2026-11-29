package kms

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
)

// crc32c returns the base64-encoded CRC32C checksum that GCP APIs use for
// integrity fields.
func crc32c(data []byte) string {
	crc := ^uint32(0)
	for _, b := range data {
		crc ^= uint32(b)
		for i := 0; i < 8; i++ {
			mask := -(crc & 1)
			crc = crc>>1 ^ (0x82f63b78 & mask)
		}
	}
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], ^crc)
	return base64.StdEncoding.EncodeToString(buf[:])
}

// hmacSum computes the HMAC tag with the SHA variant the algorithm names.
// HMAC_SHA224 uses the SHA-224 hash, which crypto.Hash does not carry as an
// HMAC-friendly constant before Go 1.24; the sha224 constructor covers it.
func hmacSum(hashName string, secret, data []byte) []byte {
	h := hashAlgo(hashName).New
	if hashName == digestSHA224 {
		h = sha512.New384
	}
	mac := hmac.New(h, secret)
	mac.Write(data)
	return mac.Sum(nil)
}
