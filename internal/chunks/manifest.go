// Package chunks describes immutable file revisions independently of the
// storage provider that holds their contents.
package chunks

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
)

const BlockSize int64 = 2 << 20

type Chunk struct {
	Hash [sha256.Size]byte
	Size int64
}

type Manifest struct {
	Size   int64
	Chunks []Chunk
}

func storeBlock(data []byte, store func(Chunk, []byte) error) (Chunk, error) {
	chunk := Chunk{Hash: sha256.Sum256(data), Size: int64(len(data))}
	return chunk, store(chunk, data)
}

// ReadAt reads only the parts of chunks intersecting the requested range.
// Load must fill its destination or return an error.
func (m Manifest) ReadAt(destination []byte, offset int64, load func(Chunk, int64, []byte) error) (int, error) {
	return m.Reader(load)(destination, offset)
}

// Reader builds a range reader with a binary-searchable chunk index.
func (m Manifest) Reader(load func(Chunk, int64, []byte) error) func([]byte, int64) (int, error) {
	ends := make([]int64, len(m.Chunks))
	var end int64
	for i, chunk := range m.Chunks {
		end += chunk.Size
		ends[i] = end
	}
	return func(destination []byte, offset int64) (int, error) {
		if offset < 0 {
			return 0, errors.New("negative read offset")
		}
		index := sort.Search(len(ends), func(i int) bool { return ends[i] > offset })
		var read int
		for offset < m.Size && read < len(destination) {
			if index >= len(ends) {
				return read, io.ErrUnexpectedEOF
			}
			chunk := m.Chunks[index]
			within := offset - (ends[index] - chunk.Size)
			length := min(ends[index]-offset, m.Size-offset, int64(len(destination)-read))
			if err := load(chunk, within, destination[read:read+int(length)]); err != nil {
				return read, err
			}
			read += int(length)
			offset += length
			index++
		}
		if read != len(destination) {
			return read, io.EOF
		}
		return read, nil
	}
}

// Edit overwrites bytes at Offset. Edits passed to Rewrite must be sorted,
// non-overlapping, and clipped to the final file size.
type Edit struct {
	Offset int64
	Data   []byte
}

// Patch describes the surviving base bytes and final writes for a revision.
type Patch struct {
	Size      int64
	Preserved int64
	Edits     []Edit
}

// ValidateEdits checks that edits fit the final size and do not overlap.
func ValidateEdits(size int64, edits []Edit) error {
	var previousEnd int64
	for _, edit := range edits {
		if edit.Offset < previousEnd || edit.Offset > size || int64(len(edit.Data)) > size-edit.Offset {
			return fmt.Errorf("invalid edit at offset %d", edit.Offset)
		}
		previousEnd = edit.Offset + int64(len(edit.Data))
	}
	return nil
}

// Rewrite preserves unaffected chunk references. preserved is the surviving
// prefix of the base revision after truncations. Gaps beyond it read as zeros.
func (m Manifest) Rewrite(size, preserved int64, edits []Edit, load func(Chunk, int64, []byte) error, store func(Chunk, []byte) error) (Manifest, error) {
	if size < 0 || preserved < 0 || preserved > min(m.Size, size) {
		return Manifest{}, errors.New("invalid revision size")
	}
	if err := ValidateEdits(size, edits); err != nil {
		return Manifest{}, err
	}
	edits = slices.DeleteFunc(slices.Clone(edits), func(edit Edit) bool { return len(edit.Data) == 0 })
	result := Manifest{Size: size}
	var buffer []byte
	var index int
	first := 0
	var zeroBlock *Chunk
	for start := int64(0); start < size; {
		end := start + min(BlockSize, size-start)
		var base Chunk
		if start < preserved {
			if index >= len(m.Chunks) {
				return Manifest{}, io.ErrUnexpectedEOF
			}
			base = m.Chunks[index]
			index++
			end = start + min(base.Size, size-start)
		}
		for first < len(edits) && edits[first].Offset+int64(len(edits[first].Data)) <= start {
			first++
		}
		unchanged := first == len(edits) || edits[first].Offset >= end
		if unchanged && end <= preserved && base.Size == end-start {
			result.Chunks = append(result.Chunks, base)
			start = end
			continue
		}
		if unchanged && start >= preserved && end-start == BlockSize && zeroBlock != nil {
			result.Chunks = append(result.Chunks, *zeroBlock)
			start = end
			continue
		}
		if int64(cap(buffer)) < end-start {
			buffer = make([]byte, end-start)
		}
		block := buffer[:end-start]
		clear(block)
		// Read only surviving base bytes outside the edited ranges.
		baseEnd, cursor := min(end, preserved), start
		for _, edit := range edits[first:] {
			if edit.Offset >= end {
				break
			}
			from := max(start, edit.Offset)
			to := min(end, edit.Offset+int64(len(edit.Data)))
			if cursor < min(from, baseEnd) {
				if err := load(base, cursor-start, block[cursor-start:min(from, baseEnd)-start]); err != nil {
					return Manifest{}, err
				}
			}
			copy(block[from-start:to-start], edit.Data[from-edit.Offset:to-edit.Offset])
			cursor = to
		}
		if cursor < baseEnd {
			if err := load(base, cursor-start, block[cursor-start:baseEnd-start]); err != nil {
				return Manifest{}, err
			}
		}
		chunk, err := storeBlock(block, store)
		if err != nil {
			return Manifest{}, err
		}
		if unchanged && start >= preserved && end-start == BlockSize {
			zeroBlock = &chunk
		}
		result.Chunks = append(result.Chunks, chunk)
		start = end
	}
	return result, nil
}
