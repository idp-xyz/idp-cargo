package evidence

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// AWS's example of a signed GET Object (Signature Version 4, "Example: GET Object"): the Authorization header as
// published.
func TestTheSignatureIsAWSsExample(t *testing.T) {
	at := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	empty := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	got := Authorization("GET", "examplebucket.s3.amazonaws.com", "/test.txt", map[string]string{"host": "examplebucket.s3.amazonaws.com",
		"range": "bytes=0-9", "x-amz-content-sha256": empty, "x-amz-date": "20130524T000000Z"}, empty, at, "us-east-1", "AKIAIOSFODNN7EXAMPLE",
		"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY")
	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request,SignedHeaders=host;range;x-amz-content-sha256;x-amz-date," +
		"Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// 验收标准_阶段8 九 2 (V2.161): a file is accepted when its content is of its type, at most 20 MB.
func TestOnlyTheTypesAccepted(t *testing.T) {
	mail := "From: carrier@example.com\r\nDate: Mon, 21 Dec 2026 10:00:00 +0800\r\nSubject: BK-1 confirmed\r\n\r\nConfirmed."
	for name, c := range map[string]struct {
		media string
		body  []byte
		ok    bool
	}{
		"a PDF":                     {MediaPDF, []byte("%PDF-1.4\n..."), true},
		"a PNG":                     {MediaPNG, []byte("\x89PNG\r\n\x1a\nrest"), true},
		"a JPEG":                    {MediaJPEG, []byte{0xFF, 0xD8, 0xFF, 0xE0}, true},
		"an e-mail":                 {MediaMail, []byte(mail), true},
		"an e-mail, folded headers": {MediaMail, []byte("From: a@b\n\tc\nX-Y: z\n\nbody"), true},
		"text called an e-mail":     {MediaMail, []byte("hello world\n\nbody"), false},
		"headers without From/Date": {MediaMail, []byte("Subject: x\n\nbody"), false},
		"HTML called a PDF":         {MediaPDF, []byte("<html>"), false},
		"a Word file":               {"application/msword", []byte("x"), false},
		"empty":                     {MediaPDF, nil, false},
		"too large":                 {MediaPDF, append([]byte("%PDF-"), make([]byte, MaxBytes)...), false},
	} {
		if err := Check(c.media, c.body); (err == nil) != c.ok || (err != nil && !errors.Is(err, ErrRefused)) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The local directory keeps the bytes by key, refuses a key that leaves it, and answers ErrNotFound.
func TestTheDirectoryKeepsTheFiles(t *testing.T) {
	ctx := context.Background()
	d := Dir{Root: t.TempDir()}
	key, err := Key("tenant-1", "EV-0123")
	if err != nil {
		t.Fatal(err)
	}
	if err = d.Put(ctx, key, MediaPDF, []byte("%PDF-1")); err != nil {
		t.Fatal(err)
	}
	if b, err := d.Get(ctx, key); err != nil || string(b) != "%PDF-1" {
		t.Fatalf("read back: %q %v", b, err)
	}
	if _, err = d.Get(ctx, "tenant-1/EV-none"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a key not held: %v", err)
	}
	for _, k := range []string{"../etc/passwd", "a/../../b", "a/b/c", "a", "a/.."} {
		if err = d.Put(ctx, k, MediaPDF, []byte("x")); !errors.Is(err, ErrRefused) {
			t.Errorf("key %q: %v", k, err)
		}
	}
	if _, err = Key("t", "../x"); !errors.Is(err, ErrRefused) {
		t.Fatalf("a storage id leaving the tenant: %v", err)
	}
	for _, tenant := range []string{"acme:cn", "ops@acme", "acme/cn", "../x"} {
		if k, err := Key(tenant, "EV-1"); err != nil || strings.Count(k, "/") != 1 || strings.Contains(k, "..") {
			t.Errorf("tenant %q: %q %v", tenant, k, err)
		}
	}
}

// The S3 store puts and gets by path, signed; a 404 is ErrNotFound.
func TestTheS3StorePutsAndGets(t *testing.T) {
	held := map[string][]byte{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AK/") || r.Header.Get("X-Amz-Content-Sha256") == "" {
			http.Error(w, "unsigned", http.StatusForbidden)
			return
		}
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			held[r.URL.Path] = b
		case http.MethodGet:
			b, ok := held[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(b)
		}
	}))
	defer srv.Close()
	s := S3{Endpoint: srv.URL, Bucket: "evidence", Region: "cn-east-1", AccessKey: "AK", SecretKey: "SK"}
	ctx := context.Background()
	if err := s.Put(ctx, "t/EV-1", MediaPDF, []byte("%PDF-1")); err != nil {
		t.Fatal(err)
	}
	if b, err := s.Get(ctx, "t/EV-1"); err != nil || string(b) != "%PDF-1" {
		t.Fatalf("read back: %q %v", b, err)
	}
	if _, ok := held["/evidence/t/EV-1"]; !ok {
		t.Fatalf("addressed by path: %v", held)
	}
	if _, err := s.Get(ctx, "t/EV-2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a key not held: %v", err)
	}
}

// A storage id is told from any other reference (V2.192).
func TestStorageIDs(t *testing.T) {
	id, err := NewStorageID()
	if err != nil || !IsStorageID(id) {
		t.Fatalf("one drawn: %q %v", id, err)
	}
	for _, ref := range []string{"", "EV-1", "mail/" + id, id + "0", id + "\n", strings.ToUpper(id), "回执 " + id} {
		if IsStorageID(ref) {
			t.Errorf("%q is taken for a storage id", ref)
		}
	}
}
