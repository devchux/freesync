package dashboard

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/devchux/freesync/internal/config"
	"github.com/devchux/freesync/internal/service"
)

func TestDashboardConnectionsPreserveLegacyAndRejectDuplicateNames(t *testing.T) {
	dir := t.TempDir()
	connections, err := readDashboardConnections(dir)
	if err != nil || len(connections) != 0 {
		t.Fatalf("read empty dashboard: %v, %v", connections, err)
	}
	makeConfig := func(bucket string) config.StorageSettings {
		return config.StorageSettings{StorageConfig: service.StorageConfig{
			Provider: service.StorageS3,
			S3:       service.S3StorageConfig{Bucket: bucket},
		}}
	}
	if err := config.WriteSettings(filepath.Join(dir, "storage.json"), makeConfig("original")); err != nil {
		t.Fatal(err)
	}
	for name, bucket := range map[string]string{"Work": "work-bucket", "Personal": "personal-bucket"} {
		if err := saveDashboardConnection(dir, savedDashboardConnection{name, makeConfig(bucket)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveDashboardConnection(dir, savedDashboardConnection{"WORK", makeConfig("replacement")}); !errors.Is(err, os.ErrExist) {
		t.Fatalf("duplicate save: expected os.ErrExist, got %v", err)
	}
	connections, err = readDashboardConnections(dir)
	if err != nil || len(connections) != 3 {
		t.Fatalf("read saved connections: %v, %v", connections, err)
	}
	for id, bucket := range map[string]string{
		"default": "original", connectionID("Work"): "work-bucket", connectionID("Personal"): "personal-bucket",
	} {
		saved, err := readDashboardConnection(dir, id)
		if err != nil || saved.Settings.S3.Bucket != bucket {
			t.Fatalf("read %q: expected bucket %q, got %q (%v)", id, bucket, saved.Settings.S3.Bucket, err)
		}
	}
}
