package config

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/devchux/freesync/internal/service"
	"golang.org/x/crypto/ssh"
	"golang.org/x/term"
)

type StorageSettings struct {
	service.StorageConfig
	PrivateKeyFile string `json:"privateKeyFile,omitempty"`
}

func StorageQueuePath(configDir string, cfg service.StorageConfig) string {
	identity := cfg.Provider + "\x00" + cfg.S3.Bucket
	if cfg.Provider == service.StorageS3 && strings.TrimSpace(cfg.S3.Endpoint) != "" {
		identity += "\x00" + strings.TrimRight(strings.TrimSpace(cfg.S3.Endpoint), "/")
	}
	if cfg.Provider == service.StorageAzureBlob {
		identity = cfg.Provider + "\x00" + strings.TrimSuffix(cfg.AzureBlob.ServiceURL, "/") + "\x00" + cfg.AzureBlob.Container
	}
	return filepath.Join(configDir, "writes", fmt.Sprintf("%x", sha256.Sum256([]byte(identity))))
}

// StorageCachePath scopes cached reads to the configured provider connection.
func StorageCachePath(configDir string, cfg service.StorageConfig) string {
	identity := StorageQueuePath("", cfg)
	switch cfg.Provider {
	case service.StorageS3:
		identity += "\x00" + cfg.S3.Region + "\x00" + cfg.S3.AccessKeyID + "\x00" + cfg.S3.CredentialRef + "\x00" + os.Getenv("AWS_PROFILE")
	case service.StorageSFTP:
		identity += "\x00" + cfg.SFTP.Address + "\x00" + cfg.SFTP.User + "\x00" + cfg.SFTP.Root
	case service.StorageCloudinary:
		if cfg.Cloudinary != nil {
			identity += "\x00" + cfg.Cloudinary.CloudName + "\x00" + cfg.Cloudinary.APIKey
		}
	}
	return filepath.Join(configDir, "read-cache", fmt.Sprintf("%x.sqlite", sha256.Sum256([]byte(identity))))
}

// ManagedQueuePath identifies the write queue shared by CLI and web mounts.
func ManagedQueuePath(configDir, endpoint, name, accountID string) string {
	identity := sha256.Sum256([]byte(endpoint + "\x00" + name + "\x00" + accountID))
	return filepath.Join(configDir, "managed-spool", fmt.Sprintf("%x", identity))
}

func LocalStoragePath(value string) (string, error) {
	if suffix, ok := strings.CutPrefix(value, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		value = filepath.Join(home, suffix)
	}
	return filepath.Abs(value)
}

func LoadStorageSettings(path string) (StorageSettings, error) {
	var cfg StorageSettings
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, errors.New("run freesync drive setup to connect a provider")
	}
	if err != nil {
		return cfg, err
	}
	err = json.Unmarshal(data, &cfg)
	return cfg, err
}

func LoadStorageCredentials(cfg StorageSettings) (StorageSettings, error) {
	if err := cfg.LoadS3Credentials(); err != nil {
		return cfg, err
	}
	return LoadStorageSignerWithPassphrase(cfg, nil, true)
}

func LoadStorageSignerWithPassphrase(cfg StorageSettings, passphrase []byte, prompt bool) (StorageSettings, error) {
	if cfg.Provider == service.StorageSFTP {
		key, err := os.ReadFile(cfg.PrivateKeyFile)
		if err != nil {
			return cfg, fmt.Errorf("read SSH key: %w", err)
		}
		cfg.SFTP.Signer, err = ssh.ParsePrivateKey(key)
		var encrypted *ssh.PassphraseMissingError
		if errors.As(err, &encrypted) && len(passphrase) > 0 {
			cfg.SFTP.Signer, err = ssh.ParsePrivateKeyWithPassphrase(key, passphrase)
		} else if encrypted != nil && prompt && term.IsTerminal(int(os.Stdin.Fd())) {
			fmt.Fprint(os.Stderr, "SSH key passphrase: ")
			passphrase, readErr := term.ReadPassword(int(os.Stdin.Fd()))
			fmt.Fprintln(os.Stderr)
			if readErr != nil {
				return cfg, readErr
			}
			cfg.SFTP.Signer, err = ssh.ParsePrivateKeyWithPassphrase(key, passphrase)
			clear(passphrase)
		}
		if err != nil {
			return cfg, fmt.Errorf("load SSH key: %w", err)
		}
	}
	return cfg, nil
}
