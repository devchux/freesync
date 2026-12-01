package dashboard

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
)

func localMutation(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Origin") != "http://"+r.Host {
		w.WriteHeader(http.StatusForbidden)
		return false
	}
	return true
}

func localJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	if !localMutation(w, r) {
		return false
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	decoder.DisallowUnknownFields()
	if media != "application/json" || decoder.Decode(target) != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return false
	}
	return true
}
