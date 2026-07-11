package gradlecache

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// checksumRecorder captures the X-Amz-Checksum-* headers of every upload
// request while behaving like a minimal S3 endpoint.
type checksumRecorder struct {
	mu      sync.Mutex
	headers []http.Header
}

func (c *checksumRecorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	c.headers = append(c.headers, r.Header.Clone())
	c.mu.Unlock()
	if r.Method == http.MethodPost && r.URL.RawQuery == "uploads" {
		_, _ = fmt.Fprint(w, `<InitiateMultipartUploadResult><UploadId>upload-1</UploadId></InitiateMultipartUploadResult>`)
		return
	}
	if r.Method == http.MethodPut {
		w.Header().Set("ETag", `"etag-1"`)
	}
}

func (c *checksumRecorder) sawChecksumHeader() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, h := range c.headers {
		if h.Get("X-Amz-Checksum-Crc64nvme") != "" || h.Get("X-Amz-Checksum-Algorithm") != "" {
			return true
		}
	}
	return false
}

func newChecksumTestClient(srv *httptest.Server, skip bool) *s3Client {
	return &s3Client{
		region:              "us-east-1",
		http:                srv.Client(),
		chunkSize:           defaultDownloadChunkSize,
		dlWorkers:           1,
		testBaseURL:         srv.URL,
		skipUploadChecksums: skip,
	}
}

func TestUploadChecksumsSentByDefault(t *testing.T) {
	rec := &checksumRecorder{}
	srv := httptest.NewServer(rec)
	defer srv.Close()

	client := newChecksumTestClient(srv, false)
	ctx := context.Background()
	payload := []byte("bundle contents")

	if err := client.put(ctx, "bkt", "k/bundle.tar.zst", bytes.NewReader(payload), int64(len(payload)), "application/zstd", nil); err != nil {
		t.Fatalf("put: %v", err)
	}
	if !rec.sawChecksumHeader() {
		t.Error("expected CRC64NVME checksum headers on upload by default")
	}
}

func TestUploadChecksumsSkipped(t *testing.T) {
	rec := &checksumRecorder{}
	srv := httptest.NewServer(rec)
	defer srv.Close()

	client := newChecksumTestClient(srv, true)
	ctx := context.Background()
	payload := []byte("bundle contents")

	if err := client.put(ctx, "bkt", "k/bundle.tar.zst", bytes.NewReader(payload), int64(len(payload)), "application/zstd", nil); err != nil {
		t.Fatalf("put: %v", err)
	}
	if _, err := client.putStreamingMultipart(ctx, "bkt", "k/stream.tar.zst", strings.NewReader("streamed contents"), "application/zstd"); err != nil {
		t.Fatalf("putStreamingMultipart: %v", err)
	}
	if rec.sawChecksumHeader() {
		t.Error("expected no X-Amz-Checksum-* headers with skipUploadChecksums")
	}
}

func TestRequestChecksumsWhenRequired(t *testing.T) {
	tests := []struct {
		value string
		want  bool
	}{
		{"", false},
		{"WHEN_SUPPORTED", false},
		{"when_supported", false},
		{"WHEN_REQUIRED", true},
		{"when_required", true},
	}
	for _, tt := range tests {
		t.Run("value="+tt.value, func(t *testing.T) {
			t.Setenv("AWS_REQUEST_CHECKSUM_CALCULATION", tt.value)
			if got := requestChecksumsWhenRequired(); got != tt.want {
				t.Errorf("requestChecksumsWhenRequired() = %v, want %v", got, tt.want)
			}
		})
	}
}
