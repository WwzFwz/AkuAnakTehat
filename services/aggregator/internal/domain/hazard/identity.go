package hazard

import (
	"crypto/sha1"
	"fmt"
)

// idNamespace is UUIDv5(NAMESPACE_URL, "https://github.com/WwzFwz/AkuAnakTehat/hazard-id").
// sensor-adapter derives the same IDs, so the value is part of docs/api/hazard-event.md.
var idNamespace = [16]byte{0xe6, 0x17, 0x3a, 0x9d, 0x69, 0x05, 0x5b, 0x06, 0xbd, 0xfe, 0x64, 0x85, 0x77, 0xb8, 0x43, 0x38}

// NewHazardID returns the deterministic UUIDv5 of source and sourceRefID.
func NewHazardID(source, sourceRefID string) string {
	digest := sha1.New()
	digest.Write(idNamespace[:])
	digest.Write([]byte(source + "|" + sourceRefID))
	sum := digest.Sum(nil)
	sum[6] = sum[6]&0x0f | 0x50
	sum[8] = sum[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}
