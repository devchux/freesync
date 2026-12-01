package storage

import (
	"context"
	"testing"

	"github.com/devchux/freesync/internal/chunks"
)

type patchTestReader struct {
	Reader
	data string
}

func (r patchTestReader) ReadRange(_ context.Context, _ FileInfo, offset int64, dst []byte) (int, error) {
	return copy(dst, r.data[offset:]), nil
}

func TestPatchPartCopiesUnchangedRangesAndRebuildsEditedRanges(t *testing.T) {
	patch := chunks.Patch{Size: 14, Preserved: 10, Edits: []chunks.Edit{
		{Offset: 5, Data: []byte("ABCD")},
		{Offset: 11, Data: []byte("X")},
	}}
	reader := patchTestReader{data: "0123456789"}
	for _, tc := range []struct {
		start, end int64
		want       string
	}{
		{0, 5, ""},
		{4, 7, "4AB"},
		{7, 14, "CD9\x00X\x00\x00"},
	} {
		data, err := readPatchPart(context.Background(), reader, FileInfo{}, patch, tc.start, tc.end, true)
		if err != nil || string(data) != tc.want {
			t.Fatalf("part [%d:%d] = %q, %v, want %q", tc.start, tc.end, data, err, tc.want)
		}
	}
}
