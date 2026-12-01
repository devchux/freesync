package cache

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestDiskPersistenceAndMetadataExpiry(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "mount.sqlite")
	disk, err := OpenDisk(path)
	if err != nil {
		t.Fatal(err)
	}
	disk.PutBlock(ctx, "file/r1/0", []byte("data"))
	disk.PutMetadata(ctx, "file", time.Now(), "r1")
	disk.PutMetadata(ctx, "expired", time.Now().Add(-time.Hour), "r0")
	disk.Close()

	disk, err = OpenDisk(path)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	if got := string(disk.Block(ctx, "file/r1/0")); got != "data" {
		t.Fatalf("persisted block = %q", got)
	}
	var revision string
	if !disk.Metadata(ctx, "file", time.Minute, &revision) || revision != "r1" {
		t.Fatalf("persisted metadata = %q", revision)
	}
	if disk.Metadata(ctx, "expired", time.Minute, &revision) {
		t.Fatal("expired metadata was reused")
	}
	disk.DeleteMetadata("file")
	if disk.Metadata(ctx, "file", time.Minute, &revision) {
		t.Fatal("invalidated metadata was reused")
	}
}
