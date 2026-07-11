package gradlecache

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// TestS3ClientCustomEndpoint verifies that a custom endpoint uses path-style
// addressing and that requests are still SigV4-signed (unlike testBaseURL,
// which skips signing).
func TestS3ClientCustomEndpoint(t *testing.T) {
	payload := []byte("bundle contents")
	var gotPath, gotAuth, gotSHA string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotSHA = r.Header.Get("X-Amz-Content-Sha256")
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(payload)
		}
	}))
	defer srv.Close()

	client := &s3Client{
		region:    "us-east-1",
		creds:     awsCreds{AccessKeyID: "test-access", SecretAccessKey: "test-secret"},
		http:      srv.Client(),
		chunkSize: defaultDownloadChunkSize,
		dlWorkers: 1,
		endpoint:  srv.URL,
	}

	ctx := context.Background()
	info, err := client.stat(ctx, "test-bucket", "abc/key/bundle.tar.zst")
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Size != int64(len(payload)) {
		t.Errorf("stat size = %d, want %d", info.Size, len(payload))
	}
	if want := "/test-bucket/abc/key/bundle.tar.zst"; gotPath != want {
		t.Errorf("path = %q, want %q (path-style addressing)", gotPath, want)
	}
	if !strings.Contains(gotAuth, "AWS4-HMAC-SHA256") || !strings.Contains(gotAuth, "Credential=test-access/") {
		t.Errorf("Authorization = %q, want SigV4 signature with test credentials", gotAuth)
	}
	if gotSHA != "UNSIGNED-PAYLOAD" {
		t.Errorf("X-Amz-Content-Sha256 = %q, want UNSIGNED-PAYLOAD", gotSHA)
	}

	r, err := client.get(ctx, "test-bucket", "abc/key/bundle.tar.zst", info)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer r.Close() //nolint:errcheck
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Errorf("get = %q, want %q", got, payload)
	}
}

func TestNewS3ClientEndpointValidation(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test-access")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test-secret")

	for _, bad := range []string{"minio:9000", "ftp://host", "http://", ":// nope"} {
		if _, err := newS3Client("us-east-1", bad); err == nil {
			t.Errorf("newS3Client(%q) = nil error, want invalid endpoint error", bad)
		}
	}

	c, err := newS3Client("us-east-1", "http://minio:9000/")
	if err != nil {
		t.Fatalf("newS3Client: %v", err)
	}
	if c.endpoint != "http://minio:9000" {
		t.Errorf("endpoint = %q, want trailing slash trimmed", c.endpoint)
	}
	if got, want := c.objectURL("bkt", "a/b.tar.zst"), "http://minio:9000/bkt/a/b.tar.zst"; got != want {
		t.Errorf("objectURL = %q, want %q", got, want)
	}

	// Default AWS behavior is unchanged when no endpoint is set.
	c, err = newS3Client("us-west-2", "")
	if err != nil {
		t.Fatalf("newS3Client: %v", err)
	}
	if got, want := c.objectURL("bkt", "a/b.tar.zst"), "https://bkt.s3.us-west-2.amazonaws.com/a/b.tar.zst"; got != want {
		t.Errorf("objectURL = %q, want %q", got, want)
	}
}
