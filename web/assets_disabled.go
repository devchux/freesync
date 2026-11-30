//go:build !dashboard

package web

import "net/http"

// Assets returns a handler for the embedded dashboard when available.
func Assets() http.Handler { return nil }
