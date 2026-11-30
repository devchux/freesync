package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/devchux/freesync/internal/service"
	"github.com/zalando/go-keyring"
)

const storageKeyringService = "FreeSync S3"

type s3Credentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

func (cfg *StorageSettings) LoadS3Credentials() error {
	if cfg.Provider != service.StorageS3 || cfg.S3.CredentialRef == "" {
		return nil
	}
	value, err := keyring.Get(storageKeyringService, cfg.S3.CredentialRef)
	if err != nil {
		return fmt.Errorf("load S3 credentials from the system credential store: %w", err)
	}
	var keys s3Credentials
	if err := json.Unmarshal([]byte(value), &keys); err != nil || keys.AccessKeyID == "" || keys.SecretAccessKey == "" {
		return errors.New("invalid S3 credentials in the system credential store")
	}
	cfg.S3.AccessKeyID = keys.AccessKeyID
	cfg.S3.SecretAccessKey = keys.SecretAccessKey
	cfg.S3.SessionToken = keys.SessionToken
	return nil
}

func (cfg StorageSettings) SaveWithStorageCredentials(save func(StorageSettings) error) error {
	if cfg.Provider != service.StorageS3 {
		cfg.S3.AccessKeyID = ""
		cfg.S3.SecretAccessKey = ""
		cfg.S3.SessionToken = ""
		return save(cfg)
	}
	if cfg.S3.AccessKeyID == "" && cfg.S3.SecretAccessKey == "" && cfg.S3.SessionToken == "" {
		return save(cfg)
	}
	if cfg.S3.AccessKeyID == "" || cfg.S3.SecretAccessKey == "" {
		return errors.New("both an S3 access key ID and secret access key are required")
	}
	keys := s3Credentials{cfg.S3.AccessKeyID, cfg.S3.SecretAccessKey, cfg.S3.SessionToken}
	value, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	var id [16]byte
	rand.Read(id[:])
	ref := hex.EncodeToString(id[:])
	if err := keyring.Set(storageKeyringService, ref, string(value)); err != nil {
		return fmt.Errorf("save S3 credentials in the system credential store: %w", err)
	}
	cfg.S3.CredentialRef = ref
	cfg.S3.AccessKeyID = ""
	cfg.S3.SecretAccessKey = ""
	cfg.S3.SessionToken = ""
	if err := save(cfg); err != nil {
		return errors.Join(err, keyring.Delete(storageKeyringService, ref))
	}
	return nil
}
