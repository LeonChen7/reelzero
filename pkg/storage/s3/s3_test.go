package s3

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The "GET Object" example from the AWS SigV4 documentation for S3.
func TestSignMatchesAWSExample(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	req.Header.Set("Range", "bytes=0-9")
	req.Header.Set("X-Amz-Content-Sha256", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")

	sign(req, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		"AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		"us-east-1", "s3", time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))

	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, " +
		"SignedHeaders=host;range;x-amz-content-sha256;x-amz-date, " +
		"Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("Authorization =\n%s\nwant\n%s", got, want)
	}
}

func TestPutAndDeleteObject(t *testing.T) {
	var gotMethod, gotPath, gotType, gotAuth, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotType, gotAuth = r.Method, r.URL.EscapedPath(), r.Header.Get("Content-Type"), r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c, err := New(Config{Endpoint: srv.URL, AccessKey: "ak", SecretKey: "sk", Bucket: "reelzero"})
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("fake video bytes")
	if err := c.PutObject(context.Background(), "videos/1/2/my clip.mp4", bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPut || gotPath != "/reelzero/videos/1/2/my%20clip.mp4" {
		t.Fatalf("got %s %s", gotMethod, gotPath)
	}
	if gotType != "video/mp4" {
		t.Fatalf("Content-Type = %q, want video/mp4 so browsers can play it", gotType)
	}
	if !strings.HasPrefix(gotAuth, "AWS4-HMAC-SHA256 Credential=ak/") {
		t.Fatalf("missing SigV4 Authorization: %q", gotAuth)
	}
	if gotBody != string(data) {
		t.Fatalf("body = %q", gotBody)
	}

	if err := c.DeleteObject(context.Background(), "videos/1/2/my clip.mp4"); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodDelete {
		t.Fatalf("got %s", gotMethod)
	}
}

func TestPutObjectReportsServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "<Error><Code>NoSuchBucket</Code></Error>", http.StatusNotFound)
	}))
	defer srv.Close()
	c, _ := New(Config{Endpoint: srv.URL, AccessKey: "ak", SecretKey: "sk", Bucket: "missing"})
	err := c.PutObject(context.Background(), "a.mp4", strings.NewReader("x"), 1)
	if err == nil || !strings.Contains(err.Error(), "NoSuchBucket") {
		t.Fatalf("err = %v, want NoSuchBucket", err)
	}
}

func TestURL(t *testing.T) {
	c, _ := New(Config{Endpoint: "http://127.0.0.1:9000/", AccessKey: "ak", SecretKey: "sk", Bucket: "reelzero"})
	if got, want := c.URL("covers/1/2/a b.jpg"), "http://127.0.0.1:9000/reelzero/covers/1/2/a%20b.jpg"; got != want {
		t.Fatalf("URL = %q, want %q", got, want)
	}
	c, _ = New(Config{Endpoint: "http://minio:9000", AccessKey: "ak", SecretKey: "sk", Bucket: "b", PublicBaseURL: "http://localhost:9000/b/"})
	if got, want := c.URL("x.mp4"), "http://localhost:9000/b/x.mp4"; got != want {
		t.Fatalf("URL = %q, want %q", got, want)
	}
}

func TestNewValidates(t *testing.T) {
	if _, err := New(Config{Endpoint: "127.0.0.1:9000", AccessKey: "a", SecretKey: "b", Bucket: "c"}); err == nil {
		t.Fatal("expected error for endpoint without scheme")
	}
	if _, err := New(Config{Endpoint: "http://x"}); err == nil {
		t.Fatal("expected error for missing credentials")
	}
}

func TestAWSUsesVirtualHostedURLs(t *testing.T) {
	c, err := New(Config{Region: "us-east-2", AccessKey: "ak", SecretKey: "sk", Bucket: "yiyu-demo"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := c.URL("videos/1/2/a.mp4"), "https://yiyu-demo.s3.us-east-2.amazonaws.com/videos/1/2/a.mp4"; got != want {
		t.Fatalf("URL = %q, want %q", got, want)
	}
	if got, want := c.objectURL("a.mp4"), "https://yiyu-demo.s3.us-east-2.amazonaws.com/a.mp4"; got != want {
		t.Fatalf("objectURL = %q, want %q", got, want)
	}
}

func TestOneKeyWithoutTheOtherIsRejected(t *testing.T) {
	if _, err := New(Config{Endpoint: "http://x", AccessKey: "ak", Bucket: "b"}); err == nil {
		t.Fatal("expected error for access key without secret key")
	}
}

// On EC2 the client reads the instance role's temporary credentials from
// IMDSv2 and sends the session token, signed, with every request.
func TestInstanceRoleCredentials(t *testing.T) {
	expires := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	var imdsCalls int
	imds := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		imdsCalls++
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/latest/api/token":
			if r.Header.Get("X-aws-ec2-metadata-token-ttl-seconds") == "" {
				http.Error(w, "missing ttl", http.StatusBadRequest)
				return
			}
			io.WriteString(w, "imds-token")
		case r.Header.Get("X-aws-ec2-metadata-token") != "imds-token":
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		case r.URL.Path == "/latest/meta-data/iam/security-credentials/":
			io.WriteString(w, "demo-videorole\n")
		case r.URL.Path == "/latest/meta-data/iam/security-credentials/demo-videorole":
			io.WriteString(w, `{"Code":"Success","AccessKeyId":"ASIATEMP","SecretAccessKey":"secret","Token":"session-token","Expiration":"`+expires+`"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer imds.Close()

	var gotToken, gotAuth string
	s3srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken, gotAuth = r.Header.Get("X-Amz-Security-Token"), r.Header.Get("Authorization")
	}))
	defer s3srv.Close()

	c, err := New(Config{Endpoint: s3srv.URL, Bucket: "b"})
	if err != nil {
		t.Fatal(err)
	}
	c.creds = newInstanceRoleCredentials(imds.URL)

	for i := 0; i < 3; i++ {
		if err := c.PutObject(context.Background(), "a.mp4", strings.NewReader("x"), 1); err != nil {
			t.Fatal(err)
		}
	}
	if gotToken != "session-token" {
		t.Fatalf("X-Amz-Security-Token = %q", gotToken)
	}
	if !strings.Contains(gotAuth, "Credential=ASIATEMP/") || !strings.Contains(gotAuth, "x-amz-security-token") {
		t.Fatalf("Authorization does not use and sign the role credentials: %q", gotAuth)
	}
	if imdsCalls != 3 {
		t.Fatalf("IMDS called %d times, want 3 (credentials should be cached across requests)", imdsCalls)
	}
}
