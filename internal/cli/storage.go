package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/config"
	"github.com/devchux/freesync/internal/service"
	"golang.org/x/term"
)

func configureProvider(setup bool) error {
	settingsFile, err := config.SettingsPath()
	if err != nil {
		return err
	}
	path := filepath.Join(filepath.Dir(settingsFile), "storage.json")
	var cfg config.StorageSettings
	if setup {
		cfg, err = promptStorage()
	} else {
		cfg, err = config.LoadStorageSettings(path)
	}
	if err != nil {
		return err
	}
	if cfg, err = config.LoadStorageSigner(cfg); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	store, err := service.NewStorage(ctx, cfg.StorageConfig)
	if err != nil {
		return err
	}
	objects, err := store.List(ctx, "")
	if err != nil {
		return fmt.Errorf("verify storage access: %w", err)
	}
	if !setup {
		return json.NewEncoder(os.Stdout).Encode(objects)
	}
	if err := config.WriteSettings(path, cfg); err != nil {
		return fmt.Errorf("save storage settings: %w", err)
	}
	fmt.Fprintf(os.Stderr, "Connected to %s. Found %d objects. Run freesync drive list to view them.\n", cfg.Provider, len(objects))
	return nil
}

func promptStorage() (config.StorageSettings, error) {
	var cfg config.StorageSettings
	reader := bufio.NewScanner(os.Stdin)
	ask := func(label string) string {
		fmt.Fprint(os.Stderr, label)
		if !reader.Scan() {
			return ""
		}
		return strings.TrimSpace(reader.Text())
	}
	cfg.Provider = strings.ToLower(ask("Storage provider (s3, azure-blob, sftp, cloudinary): "))
	switch cfg.Provider {
	case service.StorageS3:
		cfg.S3.Bucket = ask("S3 bucket name (uses your AWS credentials): ")
	case service.StorageAzureBlob:
		cfg.AzureBlob.ServiceURL = ask("Azure storage account URL (uses your Azure credentials): ")
		cfg.AzureBlob.Container = ask("Azure container name: ")
	case service.StorageSFTP:
		cfg.SFTP.Address = ask("SFTP server (host:port): ")
		cfg.SFTP.User = ask("SSH username: ")
		cfg.SFTP.Root = ask("Remote directory: ")
		keyPath := ask("SSH private key file: ")
		hosts := ask("Known hosts file [default ~/.ssh/known_hosts]: ")
		if keyPath == "" {
			return cfg, errors.New("SSH private key file is required")
		}
		if hosts == "" {
			hosts = "~/.ssh/known_hosts"
		}
		var err error
		cfg.PrivateKeyFile, err = config.LocalStoragePath(keyPath)
		if err != nil {
			return cfg, err
		}
		cfg.SFTP.KnownHostsFile, err = config.LocalStoragePath(hosts)
		if err != nil {
			return cfg, err
		}
	case service.StorageCloudinary:
		cloud := &service.CloudinaryStorageConfig{
			CloudName: ask("Cloudinary cloud name: "),
			APIKey:    ask("Cloudinary API key: "),
		}
		if err := reader.Err(); err != nil {
			return cfg, err
		}
		if term.IsTerminal(int(os.Stdin.Fd())) {
			fmt.Fprint(os.Stderr, "Cloudinary API secret: ")
			secret, err := term.ReadPassword(int(os.Stdin.Fd()))
			fmt.Fprintln(os.Stderr)
			if err != nil {
				return cfg, err
			}
			cloud.APISecret = strings.TrimSpace(string(secret))
			clear(secret)
		} else {
			cloud.APISecret = ask("Cloudinary API secret: ")
		}
		cfg.Cloudinary = cloud
	default:
		return cfg, fmt.Errorf("unsupported storage provider %q", cfg.Provider)
	}
	return cfg, reader.Err()
}
