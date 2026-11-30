package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/devchux/freesync/internal/database"
	"os"
	"path/filepath"
)

type Settings struct {
	Folder   string          `json:"folder"`
	Database database.Config `json:"database"`
}

func SettingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "freesync", "settings.json"), nil
}

func ReadSettings(path string) (Settings, error) {
	var cfg Settings
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("read settings: %w", err)
	}
	cfg.Database.Type, err = database.ParseType(cfg.Database.Type)
	return cfg, err
}

func WriteSettings(path string, cfg any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	writeErr := json.NewEncoder(file).Encode(cfg)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func MountDatabaseConfig(settingsFile string) (database.Config, error) {
	cfg, err := ReadSettings(settingsFile)
	if errors.Is(err, os.ErrNotExist) {
		return database.Config{Type: database.SQLite}, nil
	}
	if err != nil {
		return database.Config{}, fmt.Errorf("load database configuration for writable mount: %w", err)
	}
	return cfg.Database, nil
}
