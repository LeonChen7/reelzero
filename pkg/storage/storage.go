// Package storage is the single entry point for object storage.
//
// The backend is chosen at startup by STORAGE_PROVIDER:
//
//	s3 (or minio)  any S3-compatible endpoint, configured by S3_* variables (local dev uses MinIO)
//	aliyun         Aliyun OSS, configured by aliconfig.yaml (the original backend; the default)
package storage

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	appLogger "go_zero-tiktok/pkg/logger"
	"go_zero-tiktok/pkg/storage/aliyun"
	"go_zero-tiktok/pkg/storage/s3"
)

// Object types: the first segment of every object key.
const (
	ObjectTypeVideo  = aliyun.ObjectTypeVideo
	ObjectTypeCover  = aliyun.ObjectTypeCover
	ObjectTypeAvatar = aliyun.ObjectTypeAvatar
)

type backend interface {
	put(key string, r io.Reader) error
	remove(key string) error
	url(key string) string
}

var (
	initOnce sync.Once
	active   backend = disabled{}
)

// Init picks the backend from the environment. Safe to call more than once.
func Init() {
	initOnce.Do(func() {
		active = fromEnv(os.Getenv)
	})
}

func fromEnv(getenv func(string) string) backend {
	switch strings.ToLower(strings.TrimSpace(getenv("STORAGE_PROVIDER"))) {
	case "s3", "minio":
		c, err := s3.New(s3.Config{
			Endpoint:      getenv("S3_ENDPOINT"),
			Region:        getenv("S3_REGION"),
			AccessKey:     getenv("S3_ACCESS_KEY"),
			SecretKey:     getenv("S3_SECRET_KEY"),
			Bucket:        getenv("S3_BUCKET"),
			PublicBaseURL: getenv("S3_PUBLIC_BASE_URL"),
		})
		if err != nil {
			appLogger.Errorf("object storage disabled: %v", err)
			return disabled{}
		}
		appLogger.Infof("object storage: S3-compatible endpoint %s, bucket %s", getenv("S3_ENDPOINT"), getenv("S3_BUCKET"))
		return s3Backend{c}
	default:
		aliyun.LoadConfig()
		aliyun.InitClient()
		return aliyunBackend{}
	}
}

// UploadBytes stores r under key and returns the object's public URL.
func UploadBytes(r io.Reader, key string) (string, error) {
	if err := active.put(key, r); err != nil {
		return "", err
	}
	return active.url(key), nil
}

// DeleteFile removes the object at key.
func DeleteFile(key string) error { return active.remove(key) }

// BuildURL returns the public URL of key.
func BuildURL(key string) string { return active.url(key) }

// BuildObjectKey builds {type}/{userID}/{entityID}/{filename}; filename is reduced
// to its base name so a client cannot write outside its prefix.
func BuildObjectKey(objectType string, userID, entityID int64, filename string) string {
	return fmt.Sprintf("%s/%d/%d/%s", objectType, userID, entityID, filepath.Base(filename))
}

type s3Backend struct{ c *s3.Client }

func (b s3Backend) put(key string, r io.Reader) error {
	size := int64(-1)
	if br, ok := r.(*bytes.Reader); ok {
		size = int64(br.Len())
	}
	return b.c.PutObject(context.Background(), key, r, size)
}
func (b s3Backend) remove(key string) error { return b.c.DeleteObject(context.Background(), key) }
func (b s3Backend) url(key string) string   { return b.c.URL(key) }

type aliyunBackend struct{}

func (aliyunBackend) put(key string, r io.Reader) error {
	_, err := aliyun.UploadBytes(r, key)
	return err
}
func (aliyunBackend) remove(key string) error { return aliyun.DeleteFile(key) }
func (aliyunBackend) url(key string) string   { return aliyun.BuildURL(key) }

type disabled struct{}

func (disabled) put(string, io.Reader) error { return fmt.Errorf("object storage is not configured") }
func (disabled) remove(string) error         { return fmt.Errorf("object storage is not configured") }
func (disabled) url(key string) string       { return key }
