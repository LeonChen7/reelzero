package s3

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type credentials struct {
	AccessKey string
	SecretKey string
	Token     string // session token for temporary credentials
	Expires   time.Time
}

type credentialSource interface {
	get(ctx context.Context) (credentials, error)
}

type staticCredentials struct{ c credentials }

func (s staticCredentials) get(context.Context) (credentials, error) { return s.c, nil }

const defaultIMDSEndpoint = "http://169.254.169.254"

// instanceRoleCredentials reads temporary credentials of the IAM role attached
// to this EC2 instance from the instance metadata service (IMDSv2), and
// refreshes them five minutes before they expire. No key is stored anywhere.
type instanceRoleCredentials struct {
	endpoint string
	http     *http.Client
	now      func() time.Time

	mu     sync.Mutex
	cached credentials
}

func newInstanceRoleCredentials(endpoint string) *instanceRoleCredentials {
	return &instanceRoleCredentials{endpoint: endpoint, http: &http.Client{Timeout: 3 * time.Second}, now: time.Now}
}

func (r *instanceRoleCredentials) get(ctx context.Context) (credentials, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cached.AccessKey != "" && r.now().Before(r.cached.Expires.Add(-5*time.Minute)) {
		return r.cached, nil
	}
	c, err := r.fetch(ctx)
	if err != nil {
		return credentials{}, err
	}
	r.cached = c
	return c, nil
}

func (r *instanceRoleCredentials) fetch(ctx context.Context) (credentials, error) {
	token, err := r.call(ctx, http.MethodPut, "/latest/api/token", map[string]string{"X-aws-ec2-metadata-token-ttl-seconds": "21600"}, "")
	if err != nil {
		return credentials{}, fmt.Errorf("instance metadata unavailable (not on EC2, or no IAM role attached?): %w", err)
	}
	roles, err := r.call(ctx, http.MethodGet, "/latest/meta-data/iam/security-credentials/", nil, token)
	if err != nil {
		return credentials{}, fmt.Errorf("no IAM role attached to this instance: %w", err)
	}
	role := strings.TrimSpace(strings.SplitN(roles, "\n", 2)[0])
	body, err := r.call(ctx, http.MethodGet, "/latest/meta-data/iam/security-credentials/"+role, nil, token)
	if err != nil {
		return credentials{}, err
	}
	var v struct {
		Code            string
		AccessKeyId     string
		SecretAccessKey string
		Token           string
		Expiration      time.Time
	}
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		return credentials{}, fmt.Errorf("parse role credentials: %w", err)
	}
	if v.Code != "" && v.Code != "Success" {
		return credentials{}, fmt.Errorf("role credentials: %s", v.Code)
	}
	return credentials{AccessKey: v.AccessKeyId, SecretKey: v.SecretAccessKey, Token: v.Token, Expires: v.Expiration}, nil
}

func (r *instanceRoleCredentials) call(ctx context.Context, method, path string, headers map[string]string, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, method, r.endpoint+path, nil)
	if err != nil {
		return "", err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if token != "" {
		req.Header.Set("X-aws-ec2-metadata-token", token)
	}
	resp, err := r.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s %s: %s", method, path, resp.Status)
	}
	return string(b), nil
}
