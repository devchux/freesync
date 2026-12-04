package storage

import (
	"errors"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"io/fs"
	"net/http"
)

var ErrIntegrity = errors.New("content integrity verification failed")

// PermanentFailure identifies failures that need intervention before retrying.
func PermanentFailure(err error) bool {
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, ErrIntegrity) {
		return true
	}
	var response interface{ HTTPStatusCode() int }
	if errors.As(err, &response) && permanentHTTPStatus(response.HTTPStatusCode()) {
		return true
	}
	var azureResponse *azcore.ResponseError
	return errors.As(err, &azureResponse) && permanentHTTPStatus(azureResponse.StatusCode)
}

func permanentHTTPStatus(status int) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusRequestEntityTooLarge,
		http.StatusMethodNotAllowed, http.StatusUnsupportedMediaType:
		return true
	default:
		return false
	}
}
