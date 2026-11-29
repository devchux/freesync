package dashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/devchux/freesync/internal/config"
)

type dashboardConnection struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
}

type savedDashboardConnection struct {
	Name     string
	Settings config.StorageSettings
}

func connectionID(name string) string {
	hash := sha256.Sum256([]byte(strings.ToLower(name)))
	return hex.EncodeToString(hash[:])
}

func (d *dashboardStorage) connections(w http.ResponseWriter, _ *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	settingsFile, err := config.SettingsPath()
	if err == nil {
		var connections []dashboardConnection
		connections, err = readDashboardConnections(filepath.Dir(settingsFile))
		if err == nil {
			dashboardJSON(w, http.StatusOK, connections)
			return
		}
	}
	w.WriteHeader(http.StatusInternalServerError)
}

func readDashboardConnections(dir string) ([]dashboardConnection, error) {
	result := []dashboardConnection{}
	legacy, err := readLegacyDashboardConnection(dir)
	if err == nil {
		result = append(result, dashboardConnection{"default", "Default connection", legacy.Provider})
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	files, err := os.ReadDir(filepath.Join(dir, "connections"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, file := range files {
		id := strings.TrimSuffix(file.Name(), ".json")
		if file.IsDir() || file.Name() != id+".json" || !validConnectionID(id) {
			continue
		}
		saved, err := readDashboardConnection(dir, id)
		if err != nil {
			return nil, err
		}
		result = append(result, dashboardConnection{id, saved.Name, saved.Settings.Provider})
	}
	sort.SliceStable(result, func(i, j int) bool {
		return strings.ToLower(result[i].Name) < strings.ToLower(result[j].Name)
	})
	return result, nil
}

func validConnectionID(id string) bool {
	decoded, err := hex.DecodeString(id)
	return err == nil && len(decoded) == sha256.Size && id == strings.ToLower(id)
}

func readDashboardConnection(dir, id string) (savedDashboardConnection, error) {
	if id == "default" {
		cfg, err := readLegacyDashboardConnection(dir)
		return savedDashboardConnection{"Default connection", cfg}, err
	}
	if !validConnectionID(id) {
		return savedDashboardConnection{}, os.ErrNotExist
	}
	var saved savedDashboardConnection
	data, err := os.ReadFile(filepath.Join(dir, "connections", id+".json"))
	if err == nil {
		err = json.Unmarshal(data, &saved)
	}
	return saved, err
}

func readLegacyDashboardConnection(dir string) (config.StorageSettings, error) {
	var cfg config.StorageSettings
	data, err := os.ReadFile(filepath.Join(dir, "storage.json"))
	if err == nil {
		err = json.Unmarshal(data, &cfg)
	}
	return cfg, err
}

func saveDashboardConnection(dir string, saved savedDashboardConnection) error {
	root := filepath.Join(dir, "connections")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(root, ".connection-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	encodeErr := json.NewEncoder(file).Encode(saved)
	if err := errors.Join(encodeErr, file.Close()); err != nil {
		return err
	}
	return os.Link(file.Name(), filepath.Join(root, connectionID(saved.Name)+".json"))
}
