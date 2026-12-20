package web

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
)

const (
	staticDir = "static"
	// fingerprintBytes keeps URLs short while a collision between two
	// versions of one file stays out of reach.
	fingerprintBytes = 8

	cacheImmutable   = "public, max-age=31536000, immutable"
	cacheRevalidate  = "no-cache"
	fingerprintParam = "v"
)

// staticAssets serves the files under static/ and names each with a
// fingerprint of its content, so a deploy that changes a file also changes
// the URL the pages reference and browsers fetch it again.
type staticAssets struct {
	files http.Handler
	// fingerprints maps a file's URL path, such as /static/style.css, to
	// the fingerprint of its content.
	fingerprints map[string]string
}

func newStaticAssets(fsys fs.FS) (*staticAssets, error) {
	fingerprints := map[string]string{}

	err := fs.WalkDir(fsys, staticDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}

		content, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}

		fingerprints["/"+path] = fingerprint(content)

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("couldn't fingerprint static files: %w", err)
	}

	return &staticAssets{files: http.FileServerFS(fsys), fingerprints: fingerprints}, nil
}

// fingerprint names content: identical bytes give the same fingerprint and
// any change gives another.
func fingerprint(content []byte) string {
	sum := sha256.Sum256(content)

	return hex.EncodeToString(sum[:fingerprintBytes])
}

// URL is the fingerprinted URL of name, a path under static/.
func (a *staticAssets) URL(name string) string {
	path := "/" + staticDir + "/" + name

	current, ok := a.fingerprints[path]
	if !ok {
		return path
	}

	return path + "?" + fingerprintParam + "=" + current
}

// ServeHTTP serves a static file with its fingerprint as ETag. A request
// naming the current fingerprint may be cached for good, since that URL
// never serves other bytes. Any other one, such as a page from before a
// deploy asking for the previous version, must revalidate.
func (a *staticAssets) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if current, ok := a.fingerprints[r.URL.Path]; ok {
		w.Header().Set("ETag", `"`+current+`"`)

		if r.URL.Query().Get(fingerprintParam) == current {
			w.Header().Set("Cache-Control", cacheImmutable)
		} else {
			w.Header().Set("Cache-Control", cacheRevalidate)
		}
	}

	a.files.ServeHTTP(w, r)
}
