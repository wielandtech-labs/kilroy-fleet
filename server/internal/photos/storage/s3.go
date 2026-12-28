// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// S3Config says where a bucket is and how to sign in. The bucket must exist, and must not be
// public.
type S3Config struct {
	Endpoint             *url.URL // such as https://s3.eu-central-1.amazonaws.com
	Region               string
	Bucket               string
	AccessKey, SecretKey string
}

// S3 keeps photos in a bucket of an S3-compatible service.
type S3 struct {
	client *minio.Client
	bucket string
}

var _ Storage = S3{}

// NewS3 returns a storage in a bucket. It does not connect yet.
func NewS3(cfg S3Config) (S3, error) {
	client, err := minio.New(cfg.Endpoint.Host, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: cfg.Endpoint.Scheme == "https",
		Region: cfg.Region,
		// Someone waits for the answer, and the phone tries again later.
		MaxRetries: 3,
	})
	return S3{client: client, bucket: cfg.Bucket}, err
}

// Put saves a photo.
func (s S3) Put(ctx context.Context, key Key, content []byte) error {
	_, err := s.client.PutObject(ctx, s.bucket, key.name(), bytes.NewReader(content), int64(len(content)), minio.PutObjectOptions{
		ContentType: "image/jpeg",
		// Every service knows this checksum, but not all know the newer ones.
		SendContentMd5: true,
	})
	return err
}

// Get reads a photo.
func (s S3) Get(ctx context.Context, key Key) ([]byte, error) {
	object, err := s.client.GetObject(ctx, s.bucket, key.name(), minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	content, err := io.ReadAll(object)
	if minio.ToErrorResponse(err).Code == minio.NoSuchKey {
		err = ErrNotFound
	}
	_ = object.Close()
	return content, err
}

// Delete removes a photo.
func (s S3) Delete(ctx context.Context, key Key) error {
	return s.client.RemoveObject(ctx, s.bucket, key.name(), minio.RemoveObjectOptions{})
}

// Check looks for the bucket.
func (s S3) Check(ctx context.Context) error {
	found, err := s.client.BucketExists(ctx, s.bucket)
	if err == nil && !found {
		err = errors.New("there is no such bucket")
	}
	if err != nil {
		return fmt.Errorf("the photo bucket %q cannot be used: %w", s.bucket, err)
	}
	return nil
}
