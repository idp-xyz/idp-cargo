// Package evidence stores the files that records cite as evidence (V2.161; 验收标准_阶段8_费用余下与后台作业.md 九; the
// owner's thirty-ninth decision 11): an object store compatible with S3, or a local directory for development and the
// trial. It keeps bytes under a key; what a file is, whose it is and who may read it is the platform's.
package evidence

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// MaxBytes is the largest file accepted: 20 MB.
const MaxBytes = 20 << 20

// The media types accepted: PDF, an e-mail, PNG and JPEG images.
const (
	MediaPDF  = "application/pdf"
	MediaMail = "message/rfc822"
	MediaJSON = "application/json"
	MediaPNG  = "image/png"
	MediaJPEG = "image/jpeg"
)

var (
	// ErrNotFound answers a key the store does not hold.
	ErrNotFound = errors.New("evidence: not found")
	// ErrRefused answers a file too large, empty, of a type not accepted or whose content is not of its type.
	ErrRefused = errors.New("evidence: refused")
)

// Store keeps the bytes of evidence files by key.
type Store interface {
	Put(ctx context.Context, key, media string, body []byte) error
	Get(ctx context.Context, key string) ([]byte, error)
}

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,256}/[A-Za-z0-9._-]{1,128}$`)

// Key is a file's key: the tenant, hexadecimal (any tenant id a token carries, the review's L3), and its storage id of
// letters, digits, dots, dashes and underscores.
func Key(tenant, storageID string) (string, error) {
	if tenant == "" || len(tenant) > 128 {
		return "", fmt.Errorf("%w: tenant %q", ErrRefused, tenant)
	}
	k := hex.EncodeToString([]byte(tenant)) + "/" + storageID
	if !keyPattern.MatchString(k) || strings.Contains(k, "..") {
		return "", fmt.Errorf("%w: key %q", ErrRefused, k)
	}
	return k, nil
}

var storageID = regexp.MustCompile(`^EV-[0-9a-f]{32}$`)

// IsStorageID reports whether a reference has the form of a storage id (V2.192): a record that names one cites a file of
// the store, any other reference something outside it.
func IsStorageID(ref string) bool { return storageID.MatchString(ref) }

// NewStorageID draws a storage id: EV- and 32 hexadecimal characters.
func NewStorageID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "EV-" + hex.EncodeToString(b), nil
}

// Check refuses a file that is empty, larger than MaxBytes, of a media type not accepted, or whose first bytes are
// not of its type: %PDF- for a PDF, the PNG and JPEG signatures, header lines for an e-mail.
func Check(media string, body []byte) error {
	switch {
	case len(body) == 0:
		return fmt.Errorf("%w: an empty file", ErrRefused)
	case len(body) > MaxBytes:
		return fmt.Errorf("%w: at most %d bytes", ErrRefused, MaxBytes)
	}
	ok := false
	switch media {
	case MediaPDF:
		ok = bytes.HasPrefix(body, []byte("%PDF-"))
	case MediaPNG:
		ok = bytes.HasPrefix(body, []byte("\x89PNG\r\n\x1a\n"))
	case MediaJPEG:
		ok = bytes.HasPrefix(body, []byte{0xFF, 0xD8, 0xFF})
	case MediaMail:
		ok = mailHeaders(body)
	case MediaJSON: // a carrier's message (V2.170)
		ok = json.Valid(body)
	default:
		return fmt.Errorf("%w: media type %q; PDF, e-mail (message/rfc822), PNG, JPEG or JSON", ErrRefused, media)
	}
	if !ok {
		return fmt.Errorf("%w: the content is not %s", ErrRefused, media)
	}
	return nil
}

// mailHeaders reports whether an e-mail starts with header lines (a name, a colon) and has a From or Date header.
func mailHeaders(body []byte) bool {
	head := body
	if i := bytes.Index(body, []byte("\r\n\r\n")); i >= 0 {
		head = body[:i]
	} else if i = bytes.Index(body, []byte("\n\n")); i >= 0 {
		head = body[:i]
	}
	lines := strings.Split(strings.ReplaceAll(string(head), "\r\n", "\n"), "\n")
	if len(lines) == 0 {
		return false
	}
	named := regexp.MustCompile(`^[!-9;-~]+:`)
	seen := false
	for _, l := range lines {
		if l == "" || l[0] == ' ' || l[0] == '\t' {
			continue // a folded line
		}
		if !named.MatchString(l) {
			return false
		}
		name := strings.ToLower(l[:strings.IndexByte(l, ':')])
		seen = seen || name == "from" || name == "date"
	}
	return seen
}

// Dir keeps the files under a local directory, for development and the trial: each written to a temporary file and
// renamed into place, never overwritten.
type Dir struct{ Root string }

func (d Dir) path(key string) (string, error) {
	if !keyPattern.MatchString(key) || strings.Contains(key, "..") || d.Root == "" {
		return "", fmt.Errorf("%w: key %q", ErrRefused, key)
	}
	return filepath.Join(d.Root, filepath.FromSlash(key)), nil
}

func (d Dir) Put(_ context.Context, key, _ string, body []byte) error {
	p, err := d.path(key)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return err
	}
	if _, err = os.Stat(p); err == nil {
		return nil // the same key holds the same bytes: a storage id is drawn once
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(body); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

func (d Dir) Get(_ context.Context, key string) ([]byte, error) {
	p, err := d.path(key)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	return b, err
}
