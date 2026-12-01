package kms

import (
	"encoding/json"
	"strconv"
)

// crc32c computes the CRC32C checksum that KMS integrity fields carry. The
// KMS API types these fields as decimal int64 strings, so the value is
// rendered with strconv, not base64 as the GCS JSON API does.
func crc32c(data []byte) string {
	crc := ^uint32(0)
	for _, b := range data {
		crc ^= uint32(b)
		for i := 0; i < 8; i++ {
			mask := -(crc & 1)
			crc = crc>>1 ^ (0x82f63b78 & mask)
		}
	}
	return strconv.FormatUint(uint64(^crc), 10)
}

// checkCRC32C verifies an optional int64-string checksum field against data.
// An empty field means the caller sent no checksum and the check passes.
func checkCRC32C(checksum string, data []byte) bool {
	if checksum == "" {
		return true
	}
	return checksum == crc32c(data)
}

// decodeEnum accepts a JSON enum field as either the name string or the
// proto3 enum number. The real API accepts both encodings; the REST SDKs
// send numbers. An unknown number or a non-string non-number type is a
// request error.
func decodeEnum(raw json.RawMessage, numbers map[int64]string) (string, bool) {
	if len(raw) == 0 {
		return "", true
	}
	var name string
	if err := json.Unmarshal(raw, &name); err == nil {
		return name, true
	}
	var num int64
	if err := json.Unmarshal(raw, &num); err == nil {
		name, ok := numbers[num]
		return name, ok
	}
	return "", false
}
