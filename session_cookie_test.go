package mcpgrafana

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sampleCookieFile = `# Netscape HTTP Cookie File
# https://curl.haxx.se/rfc/cookie_spec.html
# This is a generated file! Do not edit.

.example.com	TRUE	/	TRUE	1893456000	other_cookie	fixed
grafana.example.com	FALSE	/	FALSE	1893456000	grafana_session	first-token
grafana.example.com	FALSE	/	FALSE	1893456000	grafana_session_expiry	1700000000
`

func writeSampleCookieFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cookies.txt")
	require.NoError(t, os.WriteFile(path, []byte(sampleCookieFile), 0o600))
	return path
}

func TestNewSessionCookieSource(t *testing.T) {
	t.Run("literal value", func(t *testing.T) {
		s, err := NewSessionCookieSource("literal-token", "", nil)
		require.NoError(t, err)
		assert.Equal(t, "literal-token", s.Value())
		assert.Equal(t, "grafana_session=literal-token", s.CookieHeader())
		assert.Zero(t, s.Expiry())
	})

	t.Run("from cookie file", func(t *testing.T) {
		s, err := NewSessionCookieSource("", writeSampleCookieFile(t), nil)
		require.NoError(t, err)
		assert.Equal(t, "first-token", s.Value())
		assert.Equal(t, int64(1700000000), s.Expiry())
	})

	t.Run("file wins over literal", func(t *testing.T) {
		s, err := NewSessionCookieSource("literal-token", writeSampleCookieFile(t), nil)
		require.NoError(t, err)
		assert.Equal(t, "first-token", s.Value())
	})

	t.Run("literal is the fallback for a file without a session cookie", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "cookies.txt")
		require.NoError(t, os.WriteFile(path, []byte("# empty\n"), 0o600))
		s, err := NewSessionCookieSource("literal-token", path, nil)
		require.NoError(t, err)
		assert.Equal(t, "literal-token", s.Value())
	})

	t.Run("no value is an error", func(t *testing.T) {
		_, err := NewSessionCookieSource("", "", nil)
		assert.Error(t, err)
	})

	t.Run("unreadable file is an error", func(t *testing.T) {
		_, err := NewSessionCookieSource("", filepath.Join(t.TempDir(), "missing.txt"), nil)
		assert.Error(t, err)
	})

	t.Run("parses CRLF line endings", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "cookies.txt")
		require.NoError(t, os.WriteFile(path, []byte(strings.ReplaceAll(sampleCookieFile, "\n", "\r\n")), 0o600))
		s, err := NewSessionCookieSource("", path, nil)
		require.NoError(t, err)
		assert.Equal(t, "first-token", s.Value())
	})
}

func TestSessionCookieSourceRotate(t *testing.T) {
	newServer := func(t *testing.T, status int, cookies []string) *httptest.Server {
		t.Helper()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, http.MethodPost, r.Method)
			require.Equal(t, sessionTokenRotatePath, r.URL.Path)
			for _, c := range cookies {
				w.Header().Add("Set-Cookie", c)
			}
			w.WriteHeader(status)
		}))
		t.Cleanup(server.Close)
		return server
	}

	t.Run("updates value, expiry and cookie header", func(t *testing.T) {
		server := newServer(t, http.StatusOK, []string{
			"grafana_session=second-token; Path=/; HttpOnly",
			"grafana_session_expiry=1799999999; Path=/",
		})

		s, err := NewSessionCookieSource("first-token", "", nil)
		require.NoError(t, err)
		require.NoError(t, s.Rotate(context.Background(), server.URL, nil))

		assert.Equal(t, "second-token", s.Value())
		assert.Equal(t, int64(1799999999), s.Expiry())
		assert.Equal(t, "grafana_session=second-token", s.CookieHeader())
	})

	t.Run("sends the current cookie", func(t *testing.T) {
		var gotCookie string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotCookie = r.Header.Get("Cookie")
			w.Header().Add("Set-Cookie", "grafana_session=next-token; Path=/")
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		s, err := NewSessionCookieSource("first-token", "", nil)
		require.NoError(t, err)
		require.NoError(t, s.Rotate(context.Background(), server.URL, nil))
		assert.Equal(t, "grafana_session=first-token", gotCookie)
	})

	t.Run("401 keeps the previous token", func(t *testing.T) {
		server := newServer(t, http.StatusUnauthorized, nil)

		s, err := NewSessionCookieSource("first-token", "", nil)
		require.NoError(t, err)
		err = s.Rotate(context.Background(), server.URL, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "401")
		assert.Equal(t, "first-token", s.Value())
	})

	t.Run("response without a session cookie is an error", func(t *testing.T) {
		server := newServer(t, http.StatusOK, []string{"unrelated=yes; Path=/"})

		s, err := NewSessionCookieSource("first-token", "", nil)
		require.NoError(t, err)
		err = s.Rotate(context.Background(), server.URL, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), sessionCookieName)
		assert.Equal(t, "first-token", s.Value())
	})
}

func TestRotateRewritesCookieFile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Set-Cookie", "grafana_session=second-token; Path=/; HttpOnly")
		w.Header().Add("Set-Cookie", "grafana_session_expiry=1799999999; Path=/")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	path := writeSampleCookieFile(t)
	s, err := NewSessionCookieSource("", path, nil)
	require.NoError(t, err)
	require.NoError(t, s.Rotate(context.Background(), server.URL, nil))

	rewritten, err := os.ReadFile(path)
	require.NoError(t, err)
	lines := strings.Split(string(rewritten), "\n")

	var session, expiry, other bool
	for _, line := range lines {
		fields := strings.Split(line, "\t")
		if len(fields) != 7 {
			continue
		}
		switch fields[5] {
		case "grafana_session":
			session = true
			assert.Equal(t, "second-token", fields[6])
			assert.Equal(t, "1799999999", fields[4])
			assert.Equal(t, "grafana.example.com", fields[0])
		case "grafana_session_expiry":
			expiry = true
			assert.Equal(t, "1799999999", fields[6])
		case "other_cookie":
			other = true
			assert.Equal(t, "fixed", fields[6])
		}
	}
	assert.True(t, session, "grafana_session row kept")
	assert.True(t, expiry, "grafana_session_expiry row kept")
	assert.True(t, other, "unrelated cookies untouched")

	// A fresh source reads the rotated token back.
	reloaded, err := NewSessionCookieSource("", path, nil)
	require.NoError(t, err)
	assert.Equal(t, "second-token", reloaded.Value())
}

func TestWriteSessionCookieFileAppendsMissingRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cookies.txt")
	require.NoError(t, os.WriteFile(path, []byte("# only a comment\n"), 0o600))

	require.NoError(t, writeSessionCookieFile(path, "fresh-token", 1799999999))

	rewritten, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(rewritten), "\tfresh-token\n")
	assert.Contains(t, string(rewritten), sessionExpiryCookieName+"\t1799999999\n")
}

func TestWriteSessionCookieFileBareFilename(t *testing.T) {
	// A bare filename must rewrite in place (temp file beside the target),
	// not in a system temp dir on another volume.
	t.Chdir(t.TempDir())
	require.NoError(t, os.WriteFile("cookies.txt", []byte("# only a comment\n"), 0o600))

	require.NoError(t, writeSessionCookieFile("cookies.txt", "bare-token", 1799999999))

	reloaded, err := NewSessionCookieSource("", "cookies.txt", nil)
	require.NoError(t, err)
	assert.Equal(t, "bare-token", reloaded.Value())
}

func TestSessionCookieSourceRun(t *testing.T) {
	var rotations int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rotations++
		w.Header().Add("Set-Cookie", "grafana_session=token-"+strconv.Itoa(rotations)+"; Path=/")
		w.Header().Add("Set-Cookie", "grafana_session_expiry=1799999999; Path=/")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	s, err := NewSessionCookieSource("first-token", "", nil)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		s.Run(ctx, GrafanaConfig{URL: server.URL}, 5*time.Millisecond)
		close(done)
	}()

	require.Eventually(t, func() bool { return rotations >= 3 }, 5*time.Second, 5*time.Millisecond,
		"Run should rotate immediately and then on every tick")
	assert.True(t, strings.HasPrefix(s.Value(), "token-"), "value should come from a rotation, got %q", s.Value())

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after context cancellation")
	}
}

func TestSessionCookieSourceRunStopsOnHungServer(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer server.Close()
	defer close(release)

	s, err := NewSessionCookieSource("first-token", "", nil)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		s.Run(ctx, GrafanaConfig{URL: server.URL, Timeout: 50 * time.Millisecond}, 5*time.Millisecond)
		close(done)
	}()

	// A hung rotate must time out (not block the loop) and be retried.
	require.Never(t, func() bool { return false }, 200*time.Millisecond, 50*time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after context cancellation despite a hung rotate")
	}
}

func TestExtractGrafanaInfoFromEnvDropsCookieForStrongerCredentials(t *testing.T) {
	source, err := NewSessionCookieSource("flag-cookie", "", nil)
	require.NoError(t, err)

	t.Run("cookie survives without a token", func(t *testing.T) {
		t.Setenv(grafanaURLEnvVar, "http://localhost:3000")
		ctx := ExtractGrafanaInfoFromEnv(WithGrafanaConfig(context.Background(), GrafanaConfig{SessionCookie: source}))
		assert.Equal(t, source, GrafanaConfigFromContext(ctx).SessionCookie)
	})

	t.Run("service account token drops the cookie", func(t *testing.T) {
		t.Setenv(grafanaURLEnvVar, "http://localhost:3000")
		t.Setenv(grafanaServiceAccountTokenEnvVar, "a-token")
		ctx := ExtractGrafanaInfoFromEnv(WithGrafanaConfig(context.Background(), GrafanaConfig{SessionCookie: source}))
		assert.Nil(t, GrafanaConfigFromContext(ctx).SessionCookie)
		assert.Equal(t, "a-token", GrafanaConfigFromContext(ctx).APIKey)
	})

	t.Run("basic auth drops the cookie", func(t *testing.T) {
		t.Setenv(grafanaURLEnvVar, "http://localhost:3000")
		t.Setenv(grafanaUsernameEnvVar, "user")
		t.Setenv(grafanaPasswordEnvVar, "pass")
		ctx := ExtractGrafanaInfoFromEnv(WithGrafanaConfig(context.Background(), GrafanaConfig{SessionCookie: source}))
		assert.Nil(t, GrafanaConfigFromContext(ctx).SessionCookie)
	})
}

func TestExtractGrafanaInfoFromHeadersDropsCookieForURLOverride(t *testing.T) {
	source, err := NewSessionCookieSource("override-cookie", "", nil)
	require.NoError(t, err)

	req := (&http.Request{}).WithContext(context.WithValue(context.Background(), grafanaOverrideKey{}, "https://elsewhere.example.com"))
	ctx := ExtractGrafanaInfoFromHeaders(WithGrafanaConfig(context.Background(), GrafanaConfig{SessionCookie: source}), req)
	assert.Nil(t, GrafanaConfigFromContext(ctx).SessionCookie)
}

func TestAuthRoundTripperSessionCookie(t *testing.T) {
	t.Run("sets cookie header when only a session cookie is present", func(t *testing.T) {
		var capturedReq *http.Request
		mock := &capturingMockRT{fn: func(req *http.Request) (*http.Response, error) {
			capturedReq = req
			return &http.Response{StatusCode: 200}, nil
		}}

		source, err := NewSessionCookieSource("my-session", "", nil)
		require.NoError(t, err)
		rt := NewAuthRoundTripper(mock, "", "", "", nil, source)
		req, _ := http.NewRequest("GET", "http://example.com", nil)
		_, err = rt.RoundTrip(req)
		require.NoError(t, err)

		assert.Equal(t, "grafana_session=my-session", capturedReq.Header.Get("Cookie"))
		assert.Empty(t, capturedReq.Header.Get("Authorization"))
	})

	t.Run("api key wins over the session cookie", func(t *testing.T) {
		var capturedReq *http.Request
		mock := &capturingMockRT{fn: func(req *http.Request) (*http.Response, error) {
			capturedReq = req
			return &http.Response{StatusCode: 200}, nil
		}}

		source, err := NewSessionCookieSource("my-session", "", nil)
		require.NoError(t, err)
		rt := NewAuthRoundTripper(mock, "", "", "my-key", nil, source)
		req, _ := http.NewRequest("GET", "http://example.com", nil)
		_, err = rt.RoundTrip(req)
		require.NoError(t, err)

		assert.Equal(t, "Bearer my-key", capturedReq.Header.Get("Authorization"))
		assert.Empty(t, capturedReq.Header.Get("Cookie"))
	})

	t.Run("context config overrides the constructor value", func(t *testing.T) {
		var capturedReq *http.Request
		mock := &capturingMockRT{fn: func(req *http.Request) (*http.Response, error) {
			capturedReq = req
			return &http.Response{StatusCode: 200}, nil
		}}

		original, err := NewSessionCookieSource("original-session", "", nil)
		require.NoError(t, err)
		override, err := NewSessionCookieSource("override-session", "", nil)
		require.NoError(t, err)

		rt := NewAuthRoundTripper(mock, "", "", "", nil, original)
		ctx := WithGrafanaConfig(context.Background(), GrafanaConfig{SessionCookie: override})
		req, _ := http.NewRequestWithContext(ctx, "GET", "http://example.com", nil)
		_, err = rt.RoundTrip(req)
		require.NoError(t, err)

		assert.Equal(t, "grafana_session=override-session", capturedReq.Header.Get("Cookie"))
	})
}
