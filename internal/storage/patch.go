package storage

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"sort"

	"github.com/devchux/freesync/internal/chunks"
)

func patchBase(ctx context.Context, reader Reader, key, revision string, patch chunks.Patch) (FileInfo, error) {
	file, err := reader.Stat(ctx, key)
	if errors.Is(err, fs.ErrNotExist) || err == nil && file.Revision != revision {
		return FileInfo{}, ErrFileChanged
	}
	if err != nil {
		return FileInfo{}, err
	}
	if revision == "" || patch.Size < 0 || patch.Preserved < 0 || patch.Preserved > min(file.Size, patch.Size) ||
		chunks.ValidateEdits(patch.Size, patch.Edits) != nil {
		return FileInfo{}, fs.ErrInvalid
	}
	return file, nil
}

func readPatchPart(ctx context.Context, reader Reader, file FileInfo, patch chunks.Patch, start, end int64, copyAllowed bool) ([]byte, error) {
	index := sort.Search(len(patch.Edits), func(i int) bool {
		edit := patch.Edits[i]
		return edit.Offset+int64(len(edit.Data)) > start
	})
	if copyAllowed && end <= patch.Preserved && (index == len(patch.Edits) || patch.Edits[index].Offset >= end) {
		return nil, nil // Copy the entire range on the provider.
	}
	data := make([]byte, end-start)
	readGap := func(from, to int64) error {
		to = min(to, patch.Preserved)
		if to <= from {
			return nil
		}
		part := data[from-start : to-start]
		n, err := reader.ReadRange(ctx, file, from, part)
		if err == nil && n != len(part) {
			err = io.ErrUnexpectedEOF
		}
		return err
	}
	cursor := start
	for _, edit := range patch.Edits[index:] {
		if edit.Offset >= end {
			break
		}
		from, to := max(start, edit.Offset), min(end, edit.Offset+int64(len(edit.Data)))
		if err := readGap(cursor, from); err != nil {
			return nil, err
		}
		copy(data[from-start:to-start], edit.Data[from-edit.Offset:to-edit.Offset])
		cursor = to
	}
	return data, readGap(cursor, end)
}
