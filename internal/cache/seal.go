package cache

import (
	"encoding/binary"
	"hash/crc32"
)

// castagnoli has instructions on amd64 and arm64. A SHA-256 took about four times
// as long, and nobody has to be kept from forging an entry here.
var castagnoli = crc32.MakeTable(crc32.Castagnoli)

const sealSize = crc32.Size

// Seal returns data with a checksum behind it, which also covers beside: what
// is stored apart from data and belongs to it.
func Seal(data []byte, beside ...[]byte) []byte {
	b := make([]byte, 0, len(data)+sealSize)
	return binary.LittleEndian.AppendUint32(append(b, data...), checksum(data, beside))
}

// Unseal returns the data that Seal was given. It reports false when a part of it
// or of beside is not what it was then, as after a fault of the disk.
func Unseal(sealed []byte, beside ...[]byte) ([]byte, bool) {
	n := len(sealed) - sealSize
	if n < 0 {
		return nil, false
	}
	data := sealed[:n:n]
	return data, checksum(data, beside) == binary.LittleEndian.Uint32(sealed[n:])
}

func checksum(data []byte, beside [][]byte) uint32 {
	sum := crc32.Checksum(data, castagnoli)
	for _, b := range beside {
		sum = crc32.Update(sum, castagnoli, b)
	}
	return sum
}
