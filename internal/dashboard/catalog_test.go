package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/service"
)

func TestDashboardCatalogListsImmediateChildren(t *testing.T) {
	dir := t.TempDir()
	db, err := database.Open(t.Context(), database.Config{Type: database.SQLite, Address: filepath.Join(dir, "freesync.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	catalog := service.NewCatalog(db, database.SQLite)
	for root, entries := range map[string][]service.CatalogEntry{
		"first": {
			{Path: "résumé", Directory: true},
			{Path: "résumé/child", Directory: true},
			{Path: "résumé/child/deep.txt"},
			{Path: "résumé/notes.txt"},
			{Path: "Résumé/other.txt"},
			{Path: "top.txt"},
		},
		"second": {{Path: "elsewhere.txt"}},
	} {
		if err := catalog.ReplaceEntries(t.Context(), root, entries); err != nil {
			t.Fatal(err)
		}
	}
	dashboard := dashboardStorage{dir: dir}
	for _, tc := range []struct {
		query url.Values
		want  []string
	}{
		{nil, []string{"elsewhere.txt", "résumé", "top.txt"}},
		{url.Values{"storage": {"first"}, "folder": {"résumé"}}, []string{"résumé/child", "résumé/notes.txt"}},
	} {
		response := httptest.NewRecorder()
		dashboard.catalog(response, httptest.NewRequest(http.MethodGet, "/api/direct/catalog?"+tc.query.Encode(), nil))
		var rows []service.CatalogEntry
		if err := json.Unmarshal(response.Body.Bytes(), &rows); response.Code != http.StatusOK || err != nil {
			t.Fatalf("catalog response: %d %s (%v)", response.Code, response.Body, err)
		}
		paths := make([]string, 0, len(rows))
		for _, row := range rows {
			paths = append(paths, row.Path)
		}
		slices.Sort(paths)
		if !reflect.DeepEqual(paths, tc.want) {
			t.Fatalf("paths = %v, want %v", paths, tc.want)
		}
	}
}
