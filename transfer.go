package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	linkTTL         = 5 * time.Minute
	transferTimeout = 30 * time.Minute
	uploadLimit     = 512 << 20
)

// downloadGrace is how long a finished download stays available. Some phones,
// iPhone among them, request the file again, e.g. after the user confirms
// the download, and the first response alone never reaches the Files app.
var downloadGrace = 30 * time.Second

var errExpired = errors.New("the link expired before a transfer started")

type outcome struct {
	name string
	err  error
}

type ticket struct {
	url     string
	label   string
	qrPNG   []byte
	rows    []string
	expires time.Time
	grace   time.Duration
	sent    <-chan string // the first finished download, before the grace period
	done    <-chan outcome
	stop    context.CancelFunc
}

type transfer struct {
	file    *os.File // non-nil for downloads; owned by the transfer
	name    string
	size    int64
	folder  string
	limit   int64
	host    string
	path    string
	qrPNG   []byte
	expires time.Time
	grace   time.Duration
	debug   *log.Logger // set when TOSS_DEBUG asks for a request log

	mu        sync.Mutex
	busy      bool // an upload is in progress
	used      bool // a transfer has finished
	completed chan string
	sent      chan string
}

// resource is what a request path names.
type resource int

const (
	noResource resource = iota
	pageResource
	qrResource
	fileResource
)

// startSend takes ownership of f, including when setup fails.
func startSend(ctx context.Context, f *os.File, ttl time.Duration) (*ticket, error) {
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, errors.New("choose a regular file")
	}
	h := &transfer{file: f, name: info.Name(), size: info.Size(), grace: downloadGrace}
	t, err := h.start(ctx, ttl, fmt.Sprintf("Ready to download: %s (%s)", h.name, sizeText(h.size)))
	if err != nil {
		_ = f.Close()
	}
	return t, err
}

func startReceive(ctx context.Context, dir string, ttl time.Duration) (*ticket, error) {
	folder, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(folder) // #nosec G703 -- the folder is the user's own command-line choice
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("choose a folder to save into")
	}
	h := &transfer{folder: folder, limit: uploadLimit}
	return h.start(ctx, ttl, "Saving to folder: "+folder)
}

func (h *transfer) start(ctx context.Context, ttl time.Duration, label string) (*ticket, error) {
	ip, err := lanIP()
	if err != nil {
		return nil, err
	}
	var secret [16]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return nil, err
	}
	var config net.ListenConfig
	listener, err := config.Listen(ctx, "tcp4", net.JoinHostPort(ip, "0"))
	if err != nil {
		return nil, fmt.Errorf("opening a port on %s: %w", ip, err)
	}
	h.host = listener.Addr().String()
	h.path = "/" + base64.RawURLEncoding.EncodeToString(secret[:])
	link := "http://" + h.host + h.path
	code, err := qrcode.New(link, qrcode.Medium)
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	h.qrPNG, err = code.PNG(-8)
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	rows := terminalRows(code.Bitmap())
	h.expires = time.Now().Add(ttl)
	if os.Getenv("TOSS_DEBUG") != "" {
		h.debug = log.New(debugOutput, "toss: ", log.Ltime)
	}
	h.completed = make(chan string, 1)
	h.sent = make(chan string, 1)
	done := make(chan outcome, 1)
	life, stop := context.WithCancel(ctx)
	go func() {
		result := h.serve(life, listener)
		stop()
		if h.file != nil {
			_ = h.file.Close()
		}
		done <- result
	}()
	return &ticket{
		url:     link,
		label:   label,
		qrPNG:   h.qrPNG,
		rows:    rows,
		expires: h.expires,
		grace:   h.grace,
		sent:    h.sent,
		done:    done,
		stop:    stop,
	}, nil
}

func (h *transfer) serve(ctx context.Context, listener net.Listener) outcome {
	var handler http.Handler = h
	if h.debug != nil {
		handler = h.logRequests(h)
	}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       10 * time.Second,
		ReadTimeout:       transferTimeout,
		WriteTimeout:      transferTimeout,
		MaxHeaderBytes:    32 << 10,
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	timer := time.NewTimer(time.Until(h.expires))
	defer timer.Stop()
	var result outcome
	select {
	case result.name = <-h.completed:
		if h.file != nil {
			h.sent <- result.name
			h.linger(ctx)
		}
	case <-timer.C:
		result.err = errExpired
	case <-ctx.Done():
		result.err = ctx.Err()
	case result.err = <-serveErr:
	}
	// Close the listener now. A transfer started before expiry can finish.
	drain, cancel := context.WithTimeout(ctx, transferTimeout+time.Second)
	defer cancel()
	if err := server.Shutdown(drain); err != nil {
		_ = server.Close()
	}
	if result.err != nil {
		select {
		case name := <-h.completed:
			return outcome{name: name}
		default:
		}
	}
	return result
}

// linger keeps a finished download available for the grace period, or until
// the user stops sharing.
func (h *transfer) linger(ctx context.Context) {
	timer := time.NewTimer(h.grace)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

func (h *transfer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Cache-Control", "no-store")
	// "same-origin" keeps the secret URL away from other sites. "no-referrer" would
	// make browsers send "Origin: null" with the page's own form, which the Origin
	// check below then refuses.
	header.Set("Referrer-Policy", "same-origin")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	res := h.route(r)
	if res == noResource {
		http.NotFound(w, r)
		return
	}
	post := r.Method == http.MethodPost
	if r.Method != http.MethodGet && r.Method != http.MethodHead && (!post || !h.acceptsPost(res)) {
		allow := "GET, HEAD"
		if h.acceptsPost(res) {
			allow += ", POST"
		}
		header.Set("Allow", allow)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if origin := r.Header.Get("Origin"); post && origin != "" && origin != "http://"+h.host {
		http.Error(w, "Open the link from the QR code", http.StatusForbidden)
		return
	}
	if status := h.reserve(post); status != 0 {
		message := "This link has expired. Run toss again on the laptop."
		if status == http.StatusConflict {
			message = "A transfer is already in progress."
		}
		http.Error(w, message, status)
		return
	}
	switch {
	case res == qrResource:
		h.serveQR(w, r)
	case res == fileResource:
		h.serveFile(w, r)
	case r.Method == http.MethodHead:
		header.Set("Content-Type", "text/html; charset=utf-8")
	case r.Method == http.MethodGet:
		h.page(w, http.StatusOK, "", "")
	default:
		h.serveUpload(w, r)
	}
}

// route reports which resource the request names. The secret part of the path
// is compared in constant time.
func (h *transfer) route(r *http.Request) resource {
	p := r.URL.Path
	if r.Host != h.host || len(p) < len(h.path) || !sameSecret(p[:len(h.path)], h.path) {
		return noResource
	}
	switch rest := p[len(h.path):]; {
	case rest == "":
		return pageResource
	case rest == "/qr.png":
		return qrResource
	case h.file != nil && strings.HasPrefix(rest, "/dl/"):
		return fileResource
	default:
		return noResource
	}
}

func sameSecret(got, want string) bool {
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// acceptsPost reports whether res takes POST, which only uploads use.
func (h *transfer) acceptsPost(res resource) bool {
	return res == pageResource && h.file == nil
}

// fileURL is the download link on the phone page. Ending it with the file name
// helps browsers that ignore Content-Disposition.
func (h *transfer) fileURL() string {
	return h.path + "/dl/" + url.PathEscape(h.name)
}

func (h *transfer) serveQR(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Length", strconv.Itoa(len(h.qrPNG)))
	if r.Method == http.MethodGet {
		_, _ = w.Write(h.qrPNG)
	}
}

// serveFile sends the whole file. Downloads use GET, because Safari on iOS does
// not finish downloads that answer a form POST.
func (h *transfer) serveFile(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Content-Type", "application/octet-stream")
	header.Set("Content-Length", strconv.FormatInt(h.size, 10))
	header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": h.name}))
	if r.Method == http.MethodHead {
		return
	}
	name := ""
	defer func() { h.finish(false, name) }()
	w.WriteHeader(http.StatusOK)
	if _, err := io.CopyN(w, io.NewSectionReader(h.file, 0, h.size), h.size); err != nil {
		panic(http.ErrAbortHandler)
	}
	if err := http.NewResponseController(w).Flush(); err != nil {
		return
	}
	name = h.name
}

func (h *transfer) serveUpload(w http.ResponseWriter, r *http.Request) {
	name := ""
	defer func() { h.finish(true, name) }()
	path, err := h.receive(w, r)
	if err != nil {
		h.page(w, err.status, "", err.message)
		return
	}
	name = path
	h.page(w, http.StatusCreated, filepath.Base(path), "")
}

func (h *transfer) reserve(post bool) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.used {
		// A finished download stays readable during its grace period.
		if h.file != nil && !post {
			return 0
		}
		return http.StatusGone
	}
	if !time.Now().Before(h.expires) {
		return http.StatusGone
	}
	if post {
		if h.busy {
			return http.StatusConflict
		}
		h.busy = true
	}
	return 0
}

// finish ends a request. A non-empty name marks the first finished transfer.
func (h *transfer) finish(post bool, name string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if post {
		h.busy = false
	}
	if name != "" && !h.used {
		h.used = true
		h.completed <- name
	}
}
