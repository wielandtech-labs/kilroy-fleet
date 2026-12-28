// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package storage

import (
	"net/url"
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// The Versity gateway answers like S3 and keeps everything in a folder.
const gatewayImage = "versity/versitygw:v1.12.0"

func TestS3(t *testing.T) {
	const accessKey, secretKey = "kilroy", "not-a-secret"
	container, err := testcontainers.Run(t.Context(), gatewayImage,
		testcontainers.WithEnv(map[string]string{"ROOT_ACCESS_KEY": accessKey, "ROOT_SECRET_KEY": secretKey}),
		testcontainers.WithCmd("posix", "/tmp"),
		testcontainers.WithExposedPorts("7070/tcp"),
		testcontainers.WithWaitStrategy(wait.ForListeningPort("7070/tcp")),
	)
	testcontainers.CleanupContainer(t, container)
	if err != nil {
		t.Fatal(err)
	}
	address, err := container.PortEndpoint(t.Context(), "7070/tcp", "http")
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewS3(S3Config{Endpoint: endpoint, Region: "us-east-1", Bucket: "photos", AccessKey: accessKey, SecretKey: secretKey})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(t.Context()); err == nil || !strings.Contains(err.Error(), "no such bucket") {
		t.Errorf("without a bucket: error = %v", err)
	}
	if err := s.client.MakeBucket(t.Context(), s.bucket, minio.MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	testStorage(t, s)
}
