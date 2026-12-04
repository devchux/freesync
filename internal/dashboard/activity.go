package dashboard

import (
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"strings"

	"github.com/devchux/freesync/internal/drive"
)

type activityItem struct {
	drive.Operation
	CanDelete bool `json:"canDelete"`
}

func (d *dashboardStorage) activityManager() *drive.Operations {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.status.State != "mounted" {
		return nil
	}
	return d.operations
}

func (d *dashboardStorage) activity(w http.ResponseWriter, _ *http.Request) {
	manager := d.activityManager()
	items := make([]activityItem, 0)
	drafts := make([]drive.RecoveredDraft, 0)
	issues := make([]drive.SyncIssue, 0)
	if manager != nil {
		drafts = manager.RecoveredDrafts()
		issues = manager.SyncIssues()
		for _, operation := range manager.List() {
			operation.Jobs = nil
			operation.Arguments = nil
			items = append(items, activityItem{Operation: operation, CanDelete: operation.CanDelete})
		}
	}
	dashboardJSON(w, http.StatusOK, struct {
		Available bool                   `json:"available"`
		Items     []activityItem         `json:"items"`
		Drafts    []drive.RecoveredDraft `json:"drafts"`
		Issues    []drive.SyncIssue      `json:"issues"`
	}{manager != nil, items, drafts, issues})
}

func (d *dashboardStorage) startActivity(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Program, WorkingDirectory string
	}
	if !localJSON(w, r, &input) {
		return
	}
	d.mu.Lock()
	manager, status := d.operations, d.status
	d.mu.Unlock()
	if manager == nil || status.State != "mounted" {
		http.Error(w, "Mount a drive with write access first.", http.StatusConflict)
		return
	}
	if input.WorkingDirectory == "" || strings.TrimSpace(input.Program) == "" {
		http.Error(w, "A working directory and program are required.", http.StatusBadRequest)
		return
	}
	{
		location := status.Location
		if filepath.VolumeName(location) == location {
			location += string(filepath.Separator)
		}
		root, rootErr := filepath.EvalSymlinks(location)
		cwd, cwdErr := filepath.EvalSymlinks(input.WorkingDirectory)
		folder, relErr := filepath.Rel(root, cwd)
		if !filepath.IsAbs(input.WorkingDirectory) || rootErr != nil || cwdErr != nil || relErr != nil ||
			folder == ".." || strings.HasPrefix(folder, ".."+string(filepath.Separator)) {
			http.Error(w, "Run the command from a folder inside the mounted drive.", http.StatusBadRequest)
			return
		}
		input.WorkingDirectory = filepath.ToSlash(folder)
	}
	id, err := manager.BeginTerminal(input.WorkingDirectory, input.Program)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	dashboardJSON(w, http.StatusAccepted, map[string]string{"id": id})
}

func (d *dashboardStorage) changeActivity(w http.ResponseWriter, r *http.Request) {
	if !localMutation(w, r) {
		return
	}
	manager := d.activityManager()
	if manager == nil {
		http.Error(w, "Mount the drive to manage its activity.", http.StatusConflict)
		return
	}
	id := r.PathValue("id")
	var err error
	switch r.PathValue("action") {
	case "finish":
		var input struct{ Success bool }
		if !localJSON(w, r, &input) {
			return
		}
		err = manager.FinishTerminal(id, input.Success)
	case "stop":
		err = manager.Stop(id)
	case "restart":
		err = manager.Restart(id)
	case "delete":
		err = manager.Delete(id)
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d *dashboardStorage) downloadRecoveredDraft(w http.ResponseWriter, r *http.Request) {
	manager := d.activityManager()
	if manager == nil {
		http.NotFound(w, r)
		return
	}
	file, draft, err := manager.OpenRecoveredDraft(r.PathValue("id"))
	if err != nil {
		http.Error(w, "The recovered draft could not be opened.", http.StatusNotFound)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(draft.Key)}))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, path.Base(draft.Key), draft.Saved, file)
}
