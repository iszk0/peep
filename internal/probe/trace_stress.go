//go:build peepstress

package probe

import (
	"encoding/binary"
	"encoding/json"
	"os"
)

// The namespace stress binary records matching-peer socket delivery order
// before classification. Buffer locally so logging cannot reorder reads.
type receiveTrace []uint16

func (t *receiveTrace) record(p []byte) {
	if len(p) >= 8 && (p[0] == 0 || p[0] == 129) {
		*t = append(*t, binary.BigEndian.Uint16(p[6:8]))
	}
}
func (t receiveTrace) finish(host string) {
	json.NewEncoder(os.Stderr).Encode(map[string]receiveTrace{host: t})
}
