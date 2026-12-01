package chunks

import (
	"crypto/sha256"
	"encoding/binary"
	"io"
)

const (
	minChunkSize = 256 << 10
	MaxChunkSize = 8 << 20
)

// Derive a stable Gear table from SHA-256. Chunk hashes use SHA-256
// independently, so Gear is used only to select boundaries.
var gear = func() (table [256]uint64) {
	for i := range table {
		digest := sha256.Sum256([]byte{byte(i)})
		table[i] = binary.LittleEndian.Uint64(digest[:8])
	}
	return
}()

// cut implements FastCDC with a stricter mask before the target and a
// looser mask afterward. See https://www.usenix.org/conference/atc16/technical-sessions/presentation/xia.
func cut(data []byte) int {
	const strictMask = uint64(1<<22 - 1)
	const looseMask = uint64(1<<20 - 1)
	var hash uint64
	i := minChunkSize
	for center := min(int(BlockSize), len(data)); i < center; i++ {
		hash = (hash << 1) + gear[data[i]]
		if hash&strictMask == 0 {
			return i + 1
		}
	}
	for ; i < len(data); i++ {
		hash = (hash << 1) + gear[data[i]]
		if hash&looseMask == 0 {
			return i + 1
		}
	}
	return len(data)
}

// BuildFastCDC reads a complete revision with bounded working memory.
func BuildFastCDC(source io.Reader, store func(Chunk, []byte) error) (Manifest, error) {
	var manifest Manifest
	buffer := make([]byte, 2*MaxChunkSize)
	start, end := 0, 0
	eof := false
	for {
		if !eof && end-start < MaxChunkSize {
			if len(buffer)-end < MaxChunkSize-(end-start) {
				end = copy(buffer, buffer[start:end])
				start = 0
			}
			n, err := io.ReadFull(source, buffer[end:end+MaxChunkSize-(end-start)])
			if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
				return Manifest{}, err
			}
			eof = err != nil
			end += n
		}
		if start == end {
			return manifest, nil
		}
		length := cut(buffer[start:end])
		chunk, err := storeBlock(buffer[start:start+length], store)
		if err != nil {
			return Manifest{}, err
		}
		manifest.Chunks = append(manifest.Chunks, chunk)
		manifest.Size += chunk.Size
		start += length
	}
}
