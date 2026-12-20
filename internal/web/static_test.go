package web

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const styleCSS = "body { color: #e6edf3; }\n"

func TestFingerprint(t *testing.T) {
	t.Parallel()

	identical := []byte(styleCSS)
	changed := []byte(styleCSS)
	changed[len(changed)-3]++

	assert.Equal(t, fingerprint([]byte(styleCSS)), fingerprint(identical))
	assert.NotEqual(t, fingerprint([]byte(styleCSS)), fingerprint(changed))
}

func newTestStaticAssets(t *testing.T, css string) *staticAssets {
	t.Helper()

	assets, err := newStaticAssets(fstest.MapFS{"static/style.css": {Data: []byte(css)}})
	require.NoError(t, err)

	return assets
}

func TestStaticAssets_URL(t *testing.T) {
	t.Parallel()

	assets := newTestStaticAssets(t, styleCSS)

	assert.Equal(t, "/static/style.css?v="+fingerprint([]byte(styleCSS)), assets.URL("style.css"))
	assert.Equal(t, assets.URL("style.css"), newTestStaticAssets(t, styleCSS).URL("style.css"))
	assert.NotEqual(t, assets.URL("style.css"), newTestStaticAssets(t, styleCSS+" ").URL("style.css"))
}

func serveStatic(t *testing.T, assets *staticAssets, path string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	maps.Copy(r.Header, header)

	recorder := httptest.NewRecorder()
	assets.ServeHTTP(recorder, r)

	return recorder
}

func TestStaticAssets_ServeHTTP(t *testing.T) {
	t.Parallel()

	assets := newTestStaticAssets(t, styleCSS)
	etag := `"` + fingerprint([]byte(styleCSS)) + `"`

	tests := []struct {
		name         string
		path         string
		header       http.Header
		code         int
		cacheControl string
		body         string
	}{
		{
			name: "current fingerprint", path: assets.URL("style.css"),
			code: http.StatusOK, cacheControl: "public, max-age=31536000, immutable", body: styleCSS,
		},
		{
			name: "no fingerprint", path: "/static/style.css",
			code: http.StatusOK, cacheControl: "no-cache", body: styleCSS,
		},
		{
			name: "previous fingerprint", path: "/static/style.css?v=0123456789abcdef",
			code: http.StatusOK, cacheControl: "no-cache", body: styleCSS,
		},
		{
			name: "revalidation", path: "/static/style.css", header: http.Header{"If-None-Match": {etag}},
			code: http.StatusNotModified, cacheControl: "no-cache",
		},
		{
			name: "range", path: assets.URL("style.css"), header: http.Header{"Range": {"bytes=0-3"}},
			code: http.StatusPartialContent, cacheControl: "public, max-age=31536000, immutable", body: styleCSS[:4],
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			recorder := serveStatic(t, assets, tt.path, tt.header)

			assert.Equal(t, tt.code, recorder.Code)
			assert.Equal(t, tt.cacheControl, recorder.Header().Get("Cache-Control"))
			assert.Equal(t, etag, recorder.Header().Get("ETag"))
			assert.Equal(t, tt.body, recorder.Body.String())
		})
	}
}

func TestStaticAssets_ServeHTTP_unknownFile(t *testing.T) {
	t.Parallel()

	recorder := serveStatic(t, newTestStaticAssets(t, styleCSS), "/static/missing.css", nil)

	assert.Equal(t, http.StatusNotFound, recorder.Code)
	assert.Empty(t, recorder.Header().Get("ETag"))
	assert.Empty(t, recorder.Header().Get("Cache-Control"))
}
