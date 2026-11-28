//go:build !dashboard

package web

import "net/http"

func assets() http.Handler { return nil }
