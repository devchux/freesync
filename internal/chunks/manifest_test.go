package chunks

import (
	"bytes"
	"io"
	"slices"
	"testing"
)

func TestRewriteReusesUnchangedChunks(t *testing.T) {
	original := bytes.Repeat([]byte{1}, int(3*BlockSize))
	objects := make(map[Chunk][]byte)
	var stored, loaded int
	store := func(chunk Chunk, data []byte) error {
		stored++
		objects[chunk] = bytes.Clone(data)
		return nil
	}
	load := func(chunk Chunk, offset int64, destination []byte) error {
		loaded++
		if copy(destination, objects[chunk][offset:]) != len(destination) {
			return io.ErrUnexpectedEOF
		}
		return nil
	}
	base := Manifest{Size: int64(len(original))}
	for data := range slices.Chunk(original, int(BlockSize)) {
		chunk, err := storeBlock(data, store)
		if err != nil {
			t.Fatal(err)
		}
		base.Chunks = append(base.Chunks, chunk)
	}
	stored = 0
	edit := Edit{Offset: BlockSize - 1, Data: []byte{2, 3}}
	next, err := base.Rewrite(base.Size, base.Size, []Edit{edit}, load, store)
	if err != nil {
		t.Fatal(err)
	}
	if stored != 2 || loaded != 2 || next.Chunks[2] != base.Chunks[2] {
		t.Fatalf("stored %d, loaded %d, third chunk reused %v", stored, loaded, next.Chunks[2] == base.Chunks[2])
	}
	result := make([]byte, 4)
	if _, err := next.ReadAt(result, edit.Offset-1, load); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(result, []byte{1, 2, 3, 1}) {
		t.Fatalf("read %v", result)
	}

	next, err = base.Rewrite(BlockSize+4, BlockSize+1, []Edit{{Offset: BlockSize + 3, Data: []byte{5}}}, load, store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := next.ReadAt(result, BlockSize, load); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(result, []byte{1, 0, 0, 5}) {
		t.Fatalf("truncate and extend read %v", result)
	}
}
