package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const (
	allowHeaders  = "Accept, Accept-Language, Authorization, Content-Type, DPoP, OAuth-Client-Attestation, OAuth-Client-Attestation-PoP"
	exposeHeaders = "DPoP-Nonce, WWW-Authenticate, OAuth-Client-Attestation-Challenge, Retry-After, Location"
)

func newTestRequest(method, targetURL, body string) *http.Request {
	req := httptest.NewRequest(method, "/?url="+url.QueryEscape(targetURL), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func checkCorsHeaders(t *testing.T, w *httptest.ResponseRecorder) {
	if w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Error("CORS header Access-Control-Allow-Origin is missing or incorrect")
	}
	if w.Header().Get("Access-Control-Allow-Methods") != "GET, POST, OPTIONS" {
		t.Error("CORS header Access-Control-Allow-Methods is missing or incorrect")
	}
	if w.Header().Get("Access-Control-Allow-Headers") != allowHeaders {
		t.Error("CORS header Access-Control-Allow-Headers is missing or incorrect")
	}
	if w.Header().Get("Access-Control-Expose-Headers") != exposeHeaders {
		t.Error("CORS header Access-Control-Expose-Headers is missing or incorrect")
	}
	if w.Header().Get("Access-Control-Max-Age") != "600" {
		t.Error("CORS header Access-Control-Max-Age is missing or incorrect")
	}
}

func TestProxyHandler(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			w.Write(body)
		} else {
			w.Write([]byte("backend response"))
		}
	}))
	defer backend.Close()

	t.Run("GET request", func(t *testing.T) {
		req := newTestRequest(http.MethodGet, backend.URL, "")
		w := httptest.NewRecorder()

		proxyHandler(w, req)

		resp := w.Result()
		body, _ := io.ReadAll(resp.Body)

		if string(body) != "backend response" {
			t.Errorf("Expected 'backend response', got '%s'", string(body))
		}
		checkCorsHeaders(t, w)
	})

	t.Run("POST request", func(t *testing.T) {
		req := newTestRequest(http.MethodPost, backend.URL, "test body")
		w := httptest.NewRecorder()

		proxyHandler(w, req)

		resp := w.Result()
		body, _ := io.ReadAll(resp.Body)

		if string(body) != "test body" {
			t.Errorf("Expected 'test body', got '%s'", string(body))
		}
		checkCorsHeaders(t, w)
	})

	t.Run("Missing URL parameter", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		w := httptest.NewRecorder()

		proxyHandler(w, req)

		resp := w.Result()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("Expected status 400, got %d", resp.StatusCode)
		}
		body, _ := io.ReadAll(resp.Body)
		if string(body) != "Missing url parameter\n" {
			t.Errorf("Expected 'Missing url parameter', got '%s'", string(body))
		}
		checkCorsHeaders(t, w)
	})

	t.Run("Invalid URL parameter", func(t *testing.T) {
		req := newTestRequest(http.MethodGet, "http://%", "")
		w := httptest.NewRecorder()

		proxyHandler(w, req)

		resp := w.Result()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("Expected status 400, got %d", resp.StatusCode)
		}
		body, _ := io.ReadAll(resp.Body)
		if string(body) != "Invalid url parameter\n" {
			t.Errorf("Expected 'Invalid url parameter', got '%s'", string(body))
		}
		checkCorsHeaders(t, w)
	})

	t.Run("Valid URL with JSON response", func(t *testing.T) {
		req := newTestRequest(http.MethodGet, "https://jsonplaceholder.typicode.com/posts/1", "")
		w := httptest.NewRecorder()

		proxyHandler(w, req)

		resp := w.Result()
		body, _ := io.ReadAll(resp.Body)

		expectedBody := `{
  "userId": 1,
  "id": 1,
  "title": "sunt aut facere repellat provident occaecati excepturi optio reprehenderit",
  "body": "quia et suscipit\nsuscipit recusandae consequuntur expedita et cum\nreprehenderit molestiae ut ut quas totam\nnostrum rerum est autem sunt rem eveniet architecto"
}`

		if string(body) != expectedBody {
			t.Errorf("Expected JSON body, got '%s'", string(body))
		}
		if resp.Header.Get("Content-Type") != "application/json; charset=utf-8" {
			t.Errorf("Expected content type 'application/json; charset=utf-8', got '%s'", resp.Header.Get("Content-Type"))
		}
		checkCorsHeaders(t, w)
	})

	t.Run("POST to valid URL with JSON response", func(t *testing.T) {
		reqBody := `{
		  "title": "foo",
		  "body": "bar",
		  "userId": 1
		}`
		req := newTestRequest(http.MethodPost, "https://jsonplaceholder.typicode.com/posts", reqBody)
		w := httptest.NewRecorder()

		proxyHandler(w, req)

		resp := w.Result()
		body, _ := io.ReadAll(resp.Body)

		// Check if the response body contains the expected fields
		expectedFields := []string{"title", "body", "userId", "id"}
		for _, field := range expectedFields {
			if !strings.Contains(string(body), field) {
				t.Errorf("Expected JSON body to contain field '%s', got '%s'", field, string(body))
			}
		}

		if resp.Header.Get("Content-Type") != "application/json; charset=utf-8" {
			t.Errorf("Expected content type 'application/json; charset=utf-8', got '%s'", resp.Header.Get("Content-Type"))
		}

		checkCorsHeaders(t, w)
	})
}

func TestProxyHandlerStripsCookieDomain(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Set-Cookie", "TS0114f86e=abc123; Path=/; Domain=.pre.issuer.wallet.ipzs.it; Secure")
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	req := newTestRequest(http.MethodGet, backend.URL+"/offer", "")
	w := httptest.NewRecorder()

	proxyHandler(w, req)

	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected 1 cookie, got %d", len(cookies))
	}
	cookie := cookies[0]
	if cookie.Name != "TS0114f86e" || cookie.Value != "abc123" {
		t.Errorf("unexpected cookie %q=%q", cookie.Name, cookie.Value)
	}
	if cookie.Domain != "" {
		t.Errorf("upstream cookie domain must be stripped for the proxy host, got %q", cookie.Domain)
	}
	if cookie.Path != "/" || !cookie.Secure {
		t.Errorf("expected Path=/ and Secure preserved, got Path=%q Secure=%v", cookie.Path, cookie.Secure)
	}
	if strings.Contains(strings.ToLower(w.Header().Get("Set-Cookie")), "domain=") {
		t.Errorf("Domain attribute leaked in raw header: %q", w.Header().Get("Set-Cookie"))
	}
}

func TestProxyHandlerForwardsRequestCookie(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(r.Header.Get("Cookie")))
	}))
	defer backend.Close()

	req := newTestRequest(http.MethodGet, backend.URL, "")
	req.Header.Set("Cookie", "TS0114f86e=abc123")
	w := httptest.NewRecorder()

	proxyHandler(w, req)

	body, _ := io.ReadAll(w.Result().Body)
	if string(body) != "TS0114f86e=abc123" {
		t.Errorf("expected request cookie forwarded upstream, got %q", string(body))
	}
}

func TestProxyHandlerPreflightCorsHeaders(t *testing.T) {
	req := httptest.NewRequest(http.MethodOptions, "/", nil)
	w := httptest.NewRecorder()

	proxyHandler(w, req)

	checkCorsHeaders(t, w)
	if !strings.Contains(w.Header().Get("Access-Control-Allow-Headers"), "DPoP") {
		t.Error("preflight must allow the DPoP header")
	}
}

func TestProxyHandlerExposesResponseHeaders(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	}))
	defer backend.Close()

	req := newTestRequest(http.MethodGet, backend.URL, "")
	w := httptest.NewRecorder()

	proxyHandler(w, req)

	checkCorsHeaders(t, w)
	for _, name := range []string{"DPoP-Nonce", "WWW-Authenticate", "OAuth-Client-Attestation-Challenge", "Retry-After", "Location"} {
		if !strings.Contains(w.Header().Get("Access-Control-Expose-Headers"), name) {
			t.Errorf("Access-Control-Expose-Headers must include %s", name)
		}
	}
}

func TestProxyHandlerErrorResponseHasCorsHeaders(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()

	proxyHandler(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("Expected status 400, got %d", w.Code)
	}
	checkCorsHeaders(t, w)
}

func TestProxyHandlerReplacesUpstreamCorsHeaders(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "https://upstream.example")
		w.Header().Set("Access-Control-Expose-Headers", "X-Foo")
		w.Header().Set("DPoP-Nonce", "abc")
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	req := newTestRequest(http.MethodGet, backend.URL, "")
	w := httptest.NewRecorder()

	proxyHandler(w, req)

	origins := w.Header().Values("Access-Control-Allow-Origin")
	if len(origins) != 1 || origins[0] != "*" {
		t.Errorf("expected exactly one Access-Control-Allow-Origin '*', got %q", origins)
	}
	expose := w.Header().Values("Access-Control-Expose-Headers")
	if len(expose) != 1 || expose[0] != exposeHeaders {
		t.Errorf("expected only ghisa's Access-Control-Expose-Headers, got %q", expose)
	}
	if w.Header().Get("DPoP-Nonce") != "abc" {
		t.Errorf("expected upstream DPoP-Nonce forwarded, got %q", w.Header().Get("DPoP-Nonce"))
	}
}
