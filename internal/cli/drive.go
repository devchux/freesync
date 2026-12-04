package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/config"
	"github.com/devchux/freesync/internal/drive"
	"github.com/devchux/freesync/internal/managed"
	"github.com/devchux/freesync/internal/service"
	"github.com/devchux/freesync/internal/storage"
)

const driveUsage = "Usage: freesync drive [setup | mount | list | serve | signup | create | invite | accept | revoke | export | backup | backup-token | restore] [flags]"

type driveConnection struct {
	Backend string `json:"backend"`
	Server  string `json:"server,omitempty"`
	Drive   string `json:"drive,omitempty"`
	Email   string `json:"email,omitempty"`
}

func (cfg *driveConnection) bind(flags *flag.FlagSet, backend string) {
	flags.StringVar(&cfg.Backend, "backend", backend, "drive backend (direct or managed)")
	flags.StringVar(&cfg.Server, "server", "http://127.0.0.1:8484", "managed server URL")
	flags.StringVar(&cfg.Drive, "drive", "default", "managed drive name")
	flags.StringVar(&cfg.Email, "email", "", "managed account email")
}

func runDrive(args []string) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Println(driveUsage)
		return nil
	}
	if len(args) == 0 {
		return errors.New(driveUsage)
	}
	switch args[0] {
	case "mount":
		return runDriveMount(args[1:])
	case "list":
		return runDriveList(args[1:])
	case "serve", "signup", "create", "invite", "accept", "revoke", "export", "backup", "backup-token", "restore":
		return runManagedDrive(args[0], args[1:])
	case "setup":
		var cfg driveConnection
		flags := flag.NewFlagSet("drive setup", flag.ContinueOnError)
		cfg.bind(flags, "direct")
		if err := flags.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if flags.NArg() != 0 {
			return errors.New(driveUsage)
		}
		path, err := config.SettingsPath()
		if err != nil {
			return err
		}
		switch cfg.Backend {
		case "direct":
			if err := configureProvider(); err != nil {
				return err
			}
			cfg = driveConnection{Backend: "direct"}
		case "managed":
			if _, _, err := cfg.connectManaged(); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown drive backend %q", cfg.Backend)
		}
		return config.WriteSettings(filepath.Join(filepath.Dir(path), "drive.json"), cfg)
	default:
		return errors.New(driveUsage)
	}
}

func (cfg *driveConnection) load(configDir string, flags *flag.FlagSet) error {
	if cfg.Backend == "" {
		data, err := os.ReadFile(filepath.Join(configDir, "drive.json"))
		switch {
		case errors.Is(err, os.ErrNotExist):
			cfg.Backend = "direct"
		case err != nil:
			return err
		default:
			saved := *cfg
			if err := json.Unmarshal(data, &saved); err != nil {
				return fmt.Errorf("load drive configuration: %w", err)
			}
			// Explicit connection flags take precedence over saved values.
			flags.Visit(func(f *flag.Flag) {
				switch f.Name {
				case "server":
					saved.Server = cfg.Server
				case "drive":
					saved.Drive = cfg.Drive
				case "email":
					saved.Email = cfg.Email
				}
			})
			*cfg = saved
		}
	}
	return nil
}

func runDriveList(args []string) error {
	var cfg driveConnection
	flags := flag.NewFlagSet("drive list", flag.ContinueOnError)
	cfg.bind(flags, "")
	folder := flags.String("folder", "", "directory to list")
	recursive := flags.Bool("recursive", false, "list all descendants")
	metadataTTL := flags.Duration("metadata-ttl", 0, "maximum age of a cached directory listing")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *metadataTTL < 0 || (*folder != "" && (!fs.ValidPath(*folder) || *folder == ".")) {
		return errors.New("drive list requires a valid folder and no positional arguments")
	}
	settings, err := config.SettingsPath()
	if err != nil {
		return err
	}
	configDir := filepath.Dir(settings)
	if err := cfg.load(configDir, flags); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var cachePath string
	var remote interface {
		ReadDir(context.Context, string) ([]service.DriveEntry, error)
		List(context.Context, string) ([]storage.Object, error)
	}
	switch cfg.Backend {
	case "direct":
		settings, err := config.LoadStorageSettings(filepath.Join(configDir, "storage.json"))
		if err != nil {
			return err
		}
		settings, err = config.LoadStorageCredentials(settings)
		if err != nil {
			return err
		}
		cachePath = config.StorageCachePath(configDir, settings.StorageConfig)
		remote, err = service.NewStorage(ctx, settings.StorageConfig)
		if err != nil {
			return err
		}
	case "managed":
		client, accountID, err := cfg.connectManaged()
		if err != nil {
			return err
		}
		remote = client
		cachePath = filepath.Join(config.ManagedQueuePath(configDir, cfg.Server, cfg.Drive, accountID), "read-cache.sqlite")
	default:
		return fmt.Errorf("unknown drive backend %q", cfg.Backend)
	}
	if *recursive {
		prefix := *folder
		if prefix != "" {
			prefix += "/"
		}
		objects, err := remote.List(ctx, prefix)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(objects)
	}
	disk, _ := cache.OpenDisk(cachePath)
	if disk != nil {
		defer disk.Close()
	}
	var entries []service.DriveEntry
	key := "dir:" + *folder
	if disk == nil || *metadataTTL == 0 || !disk.Metadata(ctx, key, *metadataTTL, &entries) {
		checked := time.Now()
		entries, err = remote.ReadDir(ctx, *folder)
		if err != nil {
			return err
		}
		if disk != nil {
			disk.PutMetadata(ctx, key, checked, entries)
		}
	}
	objects := make([]storage.Object, 0, len(entries))
	for _, entry := range entries {
		object := entry.File
		object.Key = entry.Name
		if *folder != "" {
			object.Key = *folder + "/" + object.Key
		}
		if entry.Directory {
			object = storage.Object{Key: object.Key + "/"}
		}
		objects = append(objects, object)
	}
	return json.NewEncoder(os.Stdout).Encode(objects)
}

func runDriveMount(args []string) error {
	var cfg driveConnection
	var caches cache.Config
	flags := flag.NewFlagSet("drive mount", flag.ContinueOnError)
	cfg.bind(flags, "")
	writable := flags.Bool("write", false, "enable writable mounting with automatic deferred sync")
	deferred := flags.Bool("deferred", false, "stage writes locally and sync closed files in the background")
	hold := flags.Bool("hold", false, "stage writes until the publish command")
	immediate := flags.Bool("immediate", false, "use the legacy write queue to finish existing uploads")
	fallback := flags.Int64("cloudinary-fallback-bytes", 0, "maximum bytes for Cloudinary full-download fallback")
	spoolLimit := flags.Int64("write-spool-bytes", 8<<30, "write spool budget in bytes (default 8 GiB for direct drives, unlimited for managed drives; 0 disables the limit)")
	diskCache := flags.Bool("disk-cache", true, "persist revisioned file data and mount metadata")
	flags.DurationVar(&caches.DataTTL, "data-ttl", 30*time.Second, "file data cache lifetime")
	flags.DurationVar(&caches.MetadataTTL, "metadata-ttl", 5*time.Second, "directory listing and file metadata cache lifetime")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *fallback < 0 || *spoolLimit < 0 || caches.DataTTL < 0 || caches.MetadataTTL < 0 {
		return errors.New("mount requires non-negative cache durations and byte limits")
	}
	if *deferred && *hold || *immediate && (*deferred || *hold) {
		return errors.New("select only one of --deferred, --hold, or --immediate")
	}
	if flags.NArg() != 0 {
		return errors.New("drive mount takes no positional arguments")
	}
	path, err := config.SettingsPath()
	if err != nil {
		return err
	}
	configDir := filepath.Dir(path)
	if err := cfg.load(configDir, flags); err != nil {
		return err
	}
	var remote drive.MountStorage
	var spool string
	switch cfg.Backend {
	case "direct":
		provider, err := config.LoadStorageSettings(filepath.Join(configDir, "storage.json"))
		if err != nil {
			return err
		}
		provider, err = config.LoadStorageCredentials(provider)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		store, err := service.NewStorage(ctx, provider.StorageConfig)
		cancel()
		if err != nil {
			return err
		}
		if *fallback > 0 {
			cleanup, err := store.EnableCloudinaryFallback(*fallback)
			if err != nil {
				return err
			}
			defer cleanup()
		}
		remote = store
		spool = config.StorageQueuePath(configDir, provider.StorageConfig)
		caches.DiskPath = config.StorageCachePath(configDir, provider.StorageConfig)
	case "managed":
		if *fallback > 0 {
			return errors.New("Cloudinary fallback requires a direct drive")
		}
		client, accountID, err := cfg.connectManaged()
		if err != nil {
			return err
		}
		remote = client
		spool = config.ManagedQueuePath(configDir, cfg.Server, cfg.Drive, accountID)
		caches.DiskPath = filepath.Join(spool, "read-cache.sqlite")
	default:
		return fmt.Errorf("unknown drive backend %q", cfg.Backend)
	}
	var writes *drive.WriteConfig
	if *writable || *deferred || *hold || *immediate {
		db, err := config.MountDatabaseConfig(path)
		if err != nil {
			return err
		}
		writes = &drive.WriteConfig{SpoolDir: spool, Database: db}
		if cfg.Backend == "direct" {
			writes.SpoolLimit = *spoolLimit
		} else {
			flags.Visit(func(flag *flag.Flag) {
				if flag.Name == "write-spool-bytes" {
					writes.SpoolLimit = *spoolLimit
				}
			})
		}
	}
	if writes != nil && !*immediate {
		writes.Deferred = &drive.DeferredRun{Automatic: !*hold}
	}
	if !*diskCache {
		caches.DiskPath = ""
	}
	return drive.Mount(remote, writes, caches)
}

func (cfg driveConnection) connectManaged() (*managed.Client, string, error) {
	if cfg.Email == "" {
		return nil, "", errors.New("--email is required for a managed drive")
	}
	password, err := managedPassword()
	if err != nil {
		return nil, "", err
	}
	defer clear(password)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	account, token, err := managed.Login(ctx, cfg.Server, cfg.Email, string(password))
	if err != nil {
		return nil, "", err
	}
	client, err := managed.NewClient(cfg.Server, cfg.Drive, token)
	if err != nil {
		return nil, "", err
	}
	if err := client.CheckAccess(ctx); err != nil {
		return nil, "", err
	}
	return client, account.ID, nil
}
