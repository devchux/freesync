package config

import (
	"errors"
	"testing"

	"github.com/devchux/freesync/internal/service"
	"github.com/zalando/go-keyring"
)

func TestSaveS3Credentials(t *testing.T) {
	keyring.MockInit()
	cfg := StorageSettings{StorageConfig: service.StorageConfig{
		Provider: service.StorageS3,
		S3: service.S3StorageConfig{
			Bucket: "files", AccessKeyID: "key", SecretAccessKey: "secret", SessionToken: "token",
		},
	}}

	var saved StorageSettings
	if err := cfg.SaveWithStorageCredentials(func(settings StorageSettings) error {
		saved = settings
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if saved.S3.CredentialRef == "" || saved.S3.AccessKeyID != "" ||
		saved.S3.SecretAccessKey != "" || saved.S3.SessionToken != "" {
		t.Fatal("saved settings must contain only a credential reference")
	}
	if err := saved.LoadS3Credentials(); err != nil {
		t.Fatal(err)
	}
	if saved.S3.AccessKeyID != cfg.S3.AccessKeyID || saved.S3.SecretAccessKey != cfg.S3.SecretAccessKey ||
		saved.S3.SessionToken != cfg.S3.SessionToken {
		t.Fatal("loaded credentials differ from the supplied credentials")
	}

	saveErr := errors.New("could not publish connection")
	var failedRef string
	err := cfg.SaveWithStorageCredentials(func(settings StorageSettings) error {
		failedRef = settings.S3.CredentialRef
		return saveErr
	})
	if !errors.Is(err, saveErr) {
		t.Fatalf("expected save error, got %v", err)
	}
	if _, err := keyring.Get(storageKeyringService, failedRef); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("expected the unpublished credential to be removed, got %v", err)
	}
}
