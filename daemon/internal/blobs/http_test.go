package blobs_test

import (
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

const validToken = "Bearer good"

func TestUploadThenDownload(t *testing.T) {
	server, _ := serve(t)
	const content = "0123456789"
	sha := hashOf(content)

	status, _, body := send(t, server, http.MethodPut, "/v1/blobs", strings.NewReader(content), http.Header{
		"Authorization":     {validToken},
		"Content-Type":      {"text/plain"},
		"X-Name14-Filename": {"%EB%B3%B4%EA%B3%A0%20a+b.txt"},
	})
	want := `{"sha256":"` + sha + `","size":10,"name":"보고 a+b.txt","mime":"text/plain"}`
	if status != http.StatusOK || strings.TrimSpace(body) != want {
		t.Fatalf("upload = %d %s, want 200 %s", status, body, want)
	}

	status, header, body := send(t, server, http.MethodGet, "/v1/blobs/"+sha, nil, http.Header{"Authorization": {validToken}})
	if status != http.StatusOK || body != content || header.Get("Content-Type") != "text/plain" {
		t.Errorf("download = %d %q %q", status, header.Get("Content-Type"), body)
	}
	disposition, params, err := mime.ParseMediaType(header.Get("Content-Disposition"))
	if err != nil || disposition != "attachment" || params["filename"] != "보고 a+b.txt" {
		t.Errorf("Content-Disposition = %q", header.Get("Content-Disposition"))
	}

	status, header, body = send(t, server, http.MethodGet, "/v1/blobs/"+sha, nil,
		http.Header{"Authorization": {validToken}, "Range": {"bytes=2-5"}})
	if status != http.StatusPartialContent || body != "2345" || header.Get("Content-Range") != "bytes 2-5/10" {
		t.Errorf("range = %d %q %q", status, header.Get("Content-Range"), body)
	}
}

func TestUploadReturnsTheSentNameOfStoredContent(t *testing.T) {
	server, _ := serve(t)
	for sent, name := range map[string]string{"20.png": "20.png", "%EC%82%AC%EC%A7%84_1.png": "사진_1.png"} {
		status, _, body := send(t, server, http.MethodPut, "/v1/blobs", strings.NewReader("same"), http.Header{
			"Authorization":     {validToken},
			"Content-Type":      {"image/png"},
			"X-Name14-Filename": {sent},
		})
		want := `{"sha256":"` + hashOf("same") + `","size":4,"name":"` + name + `","mime":"image/png"}`
		if status != http.StatusOK || strings.TrimSpace(body) != want {
			t.Errorf("upload = %d %s, want 200 %s", status, body, want)
		}
	}
}

func TestRequestsFailWithContractErrors(t *testing.T) {
	server, store := serve(t)
	stored := mustPut(t, store, "secret", "secret.txt")
	authorized := http.Header{"Authorization": {validToken}}
	named := func(name string) http.Header {
		return http.Header{"Authorization": {validToken}, "X-Name14-Filename": {name}}
	}

	tests := []struct {
		name, method, path string
		body               io.Reader
		header             http.Header
		status             int
		code               string
	}{
		{"unauthenticated download", http.MethodGet, "/v1/blobs/" + stored.SHA256, nil, nil, 401, "unauthorized"},
		{"unauthenticated upload", http.MethodPut, "/v1/blobs", strings.NewReader("x"), http.Header{"X-Name14-Filename": {"a"}}, 401, "unauthorized"},
		{"unknown file", http.MethodGet, "/v1/blobs/" + hashOf("unknown"), nil, authorized, 404, "not_found"},
		{"malformed hash", http.MethodGet, "/v1/blobs/x", nil, authorized, 404, "not_found"},
		{"unsupported method", http.MethodDelete, "/v1/blobs/" + stored.SHA256, nil, authorized, 404, "not_found"},
		{"missing name", http.MethodPut, "/v1/blobs", strings.NewReader("x"), authorized, 400, "bad_request"},
		{"malformed name", http.MethodPut, "/v1/blobs", strings.NewReader("x"), named("%zz"), 400, "bad_request"},
		{"name with a path", http.MethodPut, "/v1/blobs", strings.NewReader("x"), named("..%2Fevil"), 400, "bad_request"},
		{"name with a backslash", http.MethodPut, "/v1/blobs", strings.NewReader("x"), named("album%5Cphoto.png"), 400, "bad_request"},
		{"name with NUL", http.MethodPut, "/v1/blobs", strings.NewReader("x"), named("a%00.png"), 400, "bad_request"},
		{"name with a line break", http.MethodPut, "/v1/blobs", strings.NewReader("x"), named("a%0A.png"), 400, "bad_request"},
		{"name with a C1 control", http.MethodPut, "/v1/blobs", strings.NewReader("x"), named("a%C2%85.png"), 400, "bad_request"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := send(t, server, test.method, test.path, test.body, test.header)
			assertError(t, status, body, test.status, test.code)
		})
	}
}

func TestRejectedRangesReturnContractErrors(t *testing.T) {
	server, store := serve(t)
	stored := mustPut(t, store, "0123456789", "digits.txt")

	tests := []struct{ name, requested, contentRange string }{
		{"malformed", "bytes=bad", ""},
		{"unsatisfiable", "bytes=10-", "bytes */10"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			status, header, body := send(t, server, http.MethodGet, "/v1/blobs/"+stored.SHA256, nil,
				http.Header{"Authorization": {validToken}, "Range": {test.requested}})

			assertError(t, status, body, http.StatusRequestedRangeNotSatisfiable, "bad_request")
			if got := header.Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}
			if got := header.Get("Content-Range"); got != test.contentRange {
				t.Errorf("Content-Range = %q, want %q", got, test.contentRange)
			}
		})
	}
}

// The handler is called directly here: over a socket the server may close the connection
// while the client is still sending, which would race with reading the response.
func TestUploadOverTheLimitIsRejected(t *testing.T) {
	store, dir := openStore(t)
	for name, declared := range map[string]int64{"declared length": blobs.MaxSize + 1, "chunked": -1} {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPut, "/v1/blobs", zeros(blobs.MaxSize+1))
			request.ContentLength = declared
			request.Header.Set("Authorization", validToken)
			request.Header.Set("X-Name14-Filename", "big.bin")
			recorder := httptest.NewRecorder()

			store.Handler(authorize).ServeHTTP(recorder, request)

			assertError(t, recorder.Code, recorder.Body.String(), http.StatusRequestEntityTooLarge, "bad_request")
			assertFiles(t, dir)
		})
	}
}

func authorize(r *http.Request) (string, bool) {
	return "device-1", r.Header.Get("Authorization") == validToken
}

func serve(t *testing.T) (*httptest.Server, *blobs.Store) {
	t.Helper()
	store, _ := openStore(t)
	server := httptest.NewServer(store.Handler(authorize))
	t.Cleanup(server.Close)
	return server, store
}

func send(t *testing.T, server *httptest.Server, method, path string, body io.Reader, header http.Header) (int, http.Header, string) {
	t.Helper()
	request, err := http.NewRequest(method, server.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if header != nil {
		request.Header = header
	}
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	content, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, response.Header, string(content)
}

func assertError(t *testing.T, status int, body string, wantStatus int, wantCode string) {
	t.Helper()
	if want := `{"error":"` + wantCode + `"}`; status != wantStatus || strings.TrimSpace(body) != want {
		t.Errorf("response = %d %s, want %d %s", status, body, wantStatus, want)
	}
}
