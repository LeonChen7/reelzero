// Package s3 is a minimal client for S3-compatible object storage (MinIO, AWS S3, R2, ...).
//
// It implements only what this project needs — PutObject and DeleteObject with
// AWS Signature Version 4 — on top of the standard library, so it adds no
// dependencies. Credentials are static keys or, on EC2, the instance role.
// Objects are addressed path-style ({endpoint}/{bucket}/{key}) except on AWS,
// where virtual-hosted style ({bucket}.s3.{region}.amazonaws.com/{key}) is used.
package s3

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"
)

// Config describes one bucket on an S3-compatible endpoint.
type Config struct {
	Endpoint      string // e.g. http://127.0.0.1:9000; empty on AWS (derived from Region)
	Region        string // MinIO accepts any value; defaults to us-east-1
	AccessKey     string // empty: use the EC2 instance role
	SecretKey     string
	Bucket        string
	PublicBaseURL string // base for object URLs handed to browsers; defaults to the bucket's own URL
}

// Client talks to one bucket.
type Client struct {
	cfg         Config
	endpoint    *url.URL
	virtualHost bool // {bucket}.{endpoint host}/{key} instead of {endpoint}/{bucket}/{key}
	creds       credentialSource
	http        *http.Client
	now         func() time.Time
}

// New validates cfg and returns a client.
func New(cfg Config) (*Client, error) {
	if cfg.Bucket == "" {
		return nil, fmt.Errorf("s3: bucket is required")
	}
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	if cfg.Endpoint == "" {
		cfg.Endpoint = "https://s3." + cfg.Region + ".amazonaws.com"
	}
	u, err := url.Parse(strings.TrimSuffix(cfg.Endpoint, "/"))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("s3: invalid endpoint %q", cfg.Endpoint)
	}
	c := &Client{cfg: cfg, endpoint: u, http: &http.Client{Timeout: 5 * time.Minute}, now: time.Now}
	c.virtualHost = strings.HasSuffix(u.Hostname(), ".amazonaws.com") && !strings.Contains(cfg.Bucket, ".")

	switch {
	case cfg.AccessKey != "" && cfg.SecretKey != "":
		c.creds = staticCredentials{credentials{AccessKey: cfg.AccessKey, SecretKey: cfg.SecretKey}}
	case cfg.AccessKey == "" && cfg.SecretKey == "":
		c.creds = newInstanceRoleCredentials(defaultIMDSEndpoint)
	default:
		return nil, fmt.Errorf("s3: set both access key and secret key, or neither (EC2 instance role)")
	}

	if cfg.PublicBaseURL == "" {
		cfg.PublicBaseURL = c.bucketBase()
	}
	c.cfg.PublicBaseURL = strings.TrimSuffix(cfg.PublicBaseURL, "/")
	return c, nil
}

// bucketBase is the URL that object keys are appended to.
func (c *Client) bucketBase() string {
	if c.virtualHost {
		return c.endpoint.Scheme + "://" + c.cfg.Bucket + "." + c.endpoint.Host
	}
	return c.endpoint.String() + "/" + encodePath(c.cfg.Bucket)
}

// PutObject uploads body under key. When size is unknown (-1) the body is sent
// chunked; S3-compatible servers accept UNSIGNED-PAYLOAD for either case.
func (c *Client) PutObject(ctx context.Context, key string, body io.Reader, size int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.objectURL(key), body)
	if err != nil {
		return err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	if ct := mime.TypeByExtension(path.Ext(key)); ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	return c.do(req)
}

// DeleteObject removes key. Deleting a missing key is not an error.
func (c *Client) DeleteObject(ctx context.Context, key string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.objectURL(key), nil)
	if err != nil {
		return err
	}
	return c.do(req)
}

// URL is the public address of key, for <video src> and <img src>.
func (c *Client) URL(key string) string {
	return c.cfg.PublicBaseURL + "/" + encodePath(key)
}

func (c *Client) objectURL(key string) string {
	return c.bucketBase() + "/" + encodePath(key)
}

func (c *Client) do(req *http.Request) error {
	cred, err := c.creds.get(req.Context())
	if err != nil {
		return fmt.Errorf("s3 credentials: %w", err)
	}
	req.Header.Set("X-Amz-Content-Sha256", unsignedPayload)
	if cred.Token != "" {
		req.Header.Set("X-Amz-Security-Token", cred.Token)
	}
	sign(req, unsignedPayload, cred.AccessKey, cred.SecretKey, c.cfg.Region, "s3", c.now())
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("s3 %s %s: %w", req.Method, req.URL.Path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("s3 %s %s: %s: %s", req.Method, req.URL.Path, resp.Status, strings.TrimSpace(string(msg)))
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

const unsignedPayload = "UNSIGNED-PAYLOAD"

// sign adds an AWS Signature Version 4 Authorization header to req.
// Every header already on req is signed, plus Host; headers the transport adds
// later (User-Agent, Accept-Encoding, Content-Length) are not.
func sign(req *http.Request, payloadHash, accessKey, secretKey, region, service string, t time.Time) {
	t = t.UTC()
	amzDate := t.Format("20060102T150405Z")
	date := t.Format("20060102")
	req.Header.Set("X-Amz-Date", amzDate)

	headers := map[string]string{"host": req.URL.Host}
	for k, v := range req.Header {
		lk := strings.ToLower(k)
		if lk == "authorization" || lk == "user-agent" {
			continue
		}
		headers[lk] = strings.TrimSpace(strings.Join(v, ","))
	}
	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}
	sort.Strings(names)

	var canonHeaders strings.Builder
	for _, k := range names {
		canonHeaders.WriteString(k + ":" + headers[k] + "\n")
	}
	signedHeaders := strings.Join(names, ";")

	canonicalURI := req.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	canonicalRequest := strings.Join([]string{
		req.Method,
		canonicalURI,
		canonicalQuery(req.URL.Query()),
		canonHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := date + "/" + region + "/" + service + "/aws4_request"
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		hexSHA256([]byte(canonicalRequest)),
	}, "\n")

	key := hmacSHA256([]byte("AWS4"+secretKey), date)
	key = hmacSHA256(key, region)
	key = hmacSHA256(key, service)
	key = hmacSHA256(key, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(key, stringToSign))

	req.Header.Set("Authorization", fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		accessKey, scope, signedHeaders, signature))
}

func canonicalQuery(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			parts = append(parts, uriEncode(k, true)+"="+uriEncode(v, true))
		}
	}
	return strings.Join(parts, "&")
}

// encodePath escapes each segment of an object key the way SigV4 expects.
func encodePath(p string) string {
	return uriEncode(p, false)
}

func uriEncode(s string, encodeSlash bool) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_', c == '.', c == '~':
			b.WriteByte(c)
		case c == '/' && !encodeSlash:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func hexSHA256(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}
