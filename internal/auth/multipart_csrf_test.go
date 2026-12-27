package auth

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

type countingReader struct {
	r    io.Reader
	read int
}

func (c *countingReader) Read(p []byte) (int, error) { n, e := c.r.Read(p); c.read += n; return n, e }
func TestMultipartRequiresAuthenticationBeforeParsing(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("_csrf", token); err != nil {
		t.Fatal(err)
	}
	f, err := mw.CreateFormFile("file", "test.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write(bytes.Repeat([]byte("x"), 2<<20)); err != nil {
		t.Fatal(err)
	}
	if err = mw.Close(); err != nil {
		t.Fatal(err)
	}
	svc := &Service{RequireAuthForMultipart: func(r *http.Request) bool { return r.URL.Path == "/upload" }}
	next := svc.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	handler := svc.CSRF(next)
	for _, tc := range []struct {
		name   string
		user   *User
		header string
		want   int
		read   bool
	}{{"anonymous", nil, "", 401, false}, {"authenticated", &User{}, "", 204, true}, {"header bypass still requires login", nil, token, 303, false}} {
		t.Run(tc.name, func(t *testing.T) {
			cr := &countingReader{r: bytes.NewReader(body.Bytes())}
			r := httptest.NewRequest("POST", "/upload", cr)
			r.Header.Set("Content-Type", mw.FormDataContentType())
			r.Header.Set("X-CSRF-Token", tc.header)
			r.AddCookie(&http.Cookie{Name: "of_csrf", Value: token})
			if tc.user != nil {
				r = r.WithContext(WithUser(r.Context(), tc.user))
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if r.MultipartForm != nil {
				defer r.MultipartForm.RemoveAll()
			}
			if w.Code != tc.want {
				t.Fatalf("status %d want %d", w.Code, tc.want)
			}
			if (cr.read > 0) != tc.read {
				t.Fatalf("unexpected body read: %d", cr.read)
			}
		})
	}
}
