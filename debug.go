package main

import (
	"io"
	"net/http"
	"os"
	"strings"
)

// debugOutput receives the request log that TOSS_DEBUG turns on. this really helps
var debugOutput io.Writer = os.Stderr

// logRequests logs every request. It shows what a phone actually asks for,
// without revealing the secret part of the URL.
func (h *transfer) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			path := strings.Replace(r.URL.Path, h.path, "/<secret>", 1)
			h.debug.Printf("%s %s %q range=%q origin=%q -> %d, %d bytes, %q",
				r.RemoteAddr, r.Method, path, r.Header.Get("Range"), r.Header.Get("Origin"), rec.status, rec.bytes, r.UserAgent())
		}()
		next.ServeHTTP(rec, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int64
	wroteHeader bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wroteHeader {
		s.status, s.wroteHeader = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(p []byte) (int, error) {
	s.wroteHeader = true
	n, err := s.ResponseWriter.Write(p)
	s.bytes += int64(n)
	return n, err
}

// Unwrap lets http.ResponseController reach the real writer to flush it.
func (s *statusRecorder) Unwrap() http.ResponseWriter {
	return s.ResponseWriter
}
