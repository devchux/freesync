package service

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/devchux/freesync/internal/storage"
	"golang.org/x/crypto/ssh"
)

const (
	StorageS3         = "s3"
	StorageAzureBlob  = "azure-blob"
	StorageSFTP       = "sftp"
	StorageCloudinary = "cloudinary"
)

var (
	ErrObjectExists   = errors.New("storage object already exists")
	ErrObjectNotFound = errors.New("storage object not found")
)

type StorageConfig struct {
	Provider   string
	S3         S3StorageConfig
	AzureBlob  AzureBlobStorageConfig
	SFTP       SFTPStorageConfig
	Cloudinary *CloudinaryStorageConfig `json:"cloudinary,omitempty"`
}

type S3StorageConfig struct {
	ConditionalCopyMoves bool `json:"conditionalCopyMoves,omitempty"`
	Bucket               string
	Endpoint             string `json:"endpoint,omitempty"`
	Region               string `json:"region,omitempty"`
	AccessKeyID          string `json:"accessKeyId,omitempty"`
	SecretAccessKey      string `json:"secretAccessKey,omitempty"`
	SessionToken         string `json:"sessionToken,omitempty"`
	CredentialRef        string `json:"credentialRef,omitempty"`
}

type AzureBlobStorageConfig struct {
	ServiceURL string
	Container  string
}

type SFTPStorageConfig struct {
	Address        string
	User           string
	Root           string
	KnownHostsFile string
	Signer         ssh.Signer `json:"-"`
}

type CloudinaryStorageConfig struct {
	CloudName string `json:"cloudName"`
	APIKey    string `json:"apiKey"`
	APISecret string `json:"apiSecret"`
}

type storageBackend interface {
	storage.Reader
	Put(context.Context, string, io.ReadSeeker) error
	List(context.Context, string) ([]storage.Object, error)
	Delete(context.Context, string) error
}

// conditionalWriter commits only against the expected revision. An empty
// revision requires the object to be absent.
type Storage struct {
	backend storageBackend
	locks   [64]sync.Mutex
}

func (s *Storage) keyLock(key string) *sync.Mutex {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(key))
	return &s.locks[hash.Sum32()%uint32(len(s.locks))]
}

// NewStorage initializes the chosen provider.
func NewStorage(ctx context.Context, cfg StorageConfig) (*Storage, error) {
	var backend storageBackend
	var err error
	switch cfg.Provider {
	case StorageS3:
		s3 := cfg.S3
		var client *storage.S3
		client, err = storage.NewS3(ctx, s3.Bucket, s3.Endpoint, s3.Region, aws.Credentials{
			AccessKeyID: s3.AccessKeyID, SecretAccessKey: s3.SecretAccessKey, SessionToken: s3.SessionToken,
		})
		if err == nil && s3.ConditionalCopyMoves {
			client.EnableConditionalCopy()
		}
		backend = client
	case StorageAzureBlob:
		backend, err = storage.NewAzureBlob(cfg.AzureBlob.ServiceURL, cfg.AzureBlob.Container)
	case StorageSFTP:
		sftp := cfg.SFTP
		backend, err = storage.NewSFTP(sftp.Address, sftp.User, sftp.Root, sftp.KnownHostsFile, sftp.Signer)
	case StorageCloudinary:
		if cfg.Cloudinary == nil {
			return nil, errors.New("Cloudinary credentials are missing")
		}
		cloud := cfg.Cloudinary
		backend, err = storage.NewCloudinary(cloud.CloudName, cloud.APIKey, cloud.APISecret)
	default:
		return nil, fmt.Errorf("unsupported storage provider %q", cfg.Provider)
	}
	if err != nil {
		return nil, fmt.Errorf("initialize %s storage: %w", cfg.Provider, err)
	}
	return &Storage{backend: backend}, nil
}

// List returns objects whose keys start with prefix.
func (s *Storage) List(ctx context.Context, prefix string) ([]storage.Object, error) {
	return s.backend.List(ctx, prefix)
}

func (s *Storage) EnableCloudinaryFallback(limit int64) (func(), error) {
	backend, ok := s.backend.(*storage.Cloudinary)
	if !ok {
		return nil, errors.New("Cloudinary fallback requires a Cloudinary connection")
	}
	return backend.EnableDownloadFallback(limit)
}
