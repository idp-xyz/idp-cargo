package evidence

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// S3 keeps the files in a bucket of an object store compatible with S3, addressed by path
// (https://endpoint/bucket/key), each request signed with AWS Signature Version 4. Most object stores in China speak it.
type S3 struct {
	Endpoint  string // such as https://oss.example.com
	Bucket    string
	Region    string
	AccessKey string
	SecretKey string
	Client    *http.Client
	Now       func() time.Time
}

func (s S3) object(key string) (*url.URL, error) {
	if !keyPattern.MatchString(key) || strings.Contains(key, "..") {
		return nil, fmt.Errorf("%w: key %q", ErrRefused, key)
	}
	u, err := url.Parse(strings.TrimRight(s.Endpoint, "/") + "/" + s.Bucket + "/" + key)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || s.Bucket == "" {
		return nil, fmt.Errorf("evidence: the S3 endpoint %q and bucket %q", s.Endpoint, s.Bucket)
	}
	return u, nil
}

func (s S3) do(ctx context.Context, method, key string, body []byte, header http.Header) (*http.Response, error) {
	u, err := s.object(key)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	maps.Copy(req.Header, header)
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	sum := sha256.Sum256(body)
	payload := hex.EncodeToString(sum[:])
	at := now().UTC()
	req.Header.Set("X-Amz-Content-Sha256", payload)
	req.Header.Set("X-Amz-Date", at.Format("20060102T150405Z"))
	signed := map[string]string{"host": u.Host, "x-amz-content-sha256": payload, "x-amz-date": at.Format("20060102T150405Z")}
	req.Header.Set("Authorization", Authorization(method, u.Host, u.EscapedPath(), signed, payload, at, s.Region, s.AccessKey, s.SecretKey))
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	return client.Do(req)
}

func (s S3) Put(ctx context.Context, key, media string, body []byte) error {
	resp, err := s.do(ctx, http.MethodPut, key, body, http.Header{"Content-Type": {media}})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("evidence: S3 PUT %s: %s %s", key, resp.Status, msg)
	}
	return nil
}

func (s S3) Get(ctx context.Context, key string) ([]byte, error) {
	resp, err := s.do(ctx, http.MethodGet, key, nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("evidence: S3 GET %s: %s %s", key, resp.Status, msg)
	}
	return io.ReadAll(io.LimitReader(resp.Body, MaxBytes+1))
}

// Authorization is the Authorization header of a request signed with AWS Signature Version 4 for the service s3: the
// method, the host, the escaped path, the headers signed (lower-case names), the payload's SHA-256 in hex, the time,
// the region and the credentials. The query string is empty.
func Authorization(method, host, path string, headers map[string]string, payload string, at time.Time, region, access, secret string) string {
	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, strings.ToLower(k))
	}
	sort.Strings(names)
	var canonical strings.Builder
	for _, k := range names {
		canonical.WriteString(k)
		canonical.WriteByte(':')
		canonical.WriteString(strings.TrimSpace(headers[k]))
		canonical.WriteByte('\n')
	}
	signedHeaders := strings.Join(names, ";")
	request := strings.Join([]string{method, path, "", canonical.String(), signedHeaders, payload}, "\n")
	day := at.UTC().Format("20060102")
	scope := day + "/" + region + "/s3/aws4_request"
	hashed := sha256.Sum256([]byte(request))
	toSign := "AWS4-HMAC-SHA256\n" + at.UTC().Format("20060102T150405Z") + "\n" + scope + "\n" + hex.EncodeToString(hashed[:])
	key := mac([]byte("AWS4"+secret), day)
	key = mac(key, region)
	key = mac(key, "s3")
	key = mac(key, "aws4_request")
	return "AWS4-HMAC-SHA256 Credential=" + access + "/" + scope + ",SignedHeaders=" + signedHeaders + ",Signature=" + hex.EncodeToString(mac(key, toSign))
}

func mac(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}
