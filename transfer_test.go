package main

import (
	"bytes"
	"context"
	"errors"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func fixtureFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readReply(t *testing.T, res *http.Response) string {
	t.Helper()
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func awaitResult(t *testing.T, ticket *ticket) outcome {
	t.Helper()
	select {
	case result := <-ticket.done:
		return result
	case <-time.After(5 * time.Second):
		t.Fatal("the session did not finish")
		return outcome{}
	}
}

// shortGrace shortens how long a finished download stays open.
func shortGrace(t *testing.T, d time.Duration) {
	t.Helper()
	saved := downloadGrace
	downloadGrace = d
	t.Cleanup(func() { downloadGrace = saved })
}

var hrefPattern = regexp.MustCompile(`href="([^"]+)"`)

// downloadFromPage opens the phone page and follows its download link, like a
// person who taps the button.
func downloadFromPage(t *testing.T, client *http.Client, pageURL string) *http.Response {
	t.Helper()
	page, err := client.Get(pageURL)
	if err != nil {
		t.Fatal(err)
	}
	body := readReply(t, page)
	match := hrefPattern.FindStringSubmatch(body)
	if page.StatusCode != http.StatusOK || match == nil {
		t.Fatalf("no download link: %d %q", page.StatusCode, body)
	}
	base, err := url.Parse(pageURL)
	if err != nil {
		t.Fatal(err)
	}
	link, err := base.Parse(html.UnescapeString(match[1]))
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Get(link.String())
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestDownloadPreviewThenTransfer(t *testing.T) {
	t.Setenv("TOSS_IP", "127.0.0.1")
	shortGrace(t, 500*time.Millisecond)
	payload := []byte{0, 1, 2, 0xff, 0, 8}
	file, err := os.Open(fixtureFile(t, t.TempDir(), "ticket é.pdf", payload))
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := startSend(context.Background(), file, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer ticket.stop()
	client := &http.Client{Timeout: 3 * time.Second}
	preview, err := client.Get(ticket.url + "/qr.png")
	if err != nil {
		t.Fatal(err)
	}
	if body := readReply(t, preview); preview.StatusCode != 200 || preview.Header.Get("Content-Type") != "image/png" || body != string(ticket.qrPNG) {
		t.Fatal("wrong QR code preview")
	}
	for _, method := range []string{"HEAD", "GET", "GET"} {
		req, err := http.NewRequest(method, ticket.url, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body := readReply(t, res)
		if res.StatusCode != 200 || (method == "GET" && !strings.Contains(body, "Download file")) {
			t.Fatalf("%s: %d %q", method, res.StatusCode, body)
		}
	}
	res := downloadFromPage(t, client, ticket.url)
	if got := readReply(t, res); got != string(payload) || res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("wrong transfer: %d %q", res.StatusCode, got)
	}
	select {
	case name := <-ticket.sent:
		if name != "ticket é.pdf" {
			t.Fatalf("sent %q", name)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the finished download was not reported")
	}
	// An iPhone asks for the file again once the user confirms the download.
	again := downloadFromPage(t, client, ticket.url)
	if got := readReply(t, again); got != string(payload) {
		t.Fatalf("a repeated request during the grace period got %d %q", again.StatusCode, got)
	}
	if result := awaitResult(t, ticket); result.err != nil || result.name != "ticket é.pdf" {
		t.Fatalf("result: %+v", result)
	}
	if res, err := client.Get(ticket.url); err == nil {
		res.Body.Close()
		t.Fatal("the port stayed open after the grace period")
	}
}

func uploadBody(t *testing.T, filename, content string) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body.Bytes(), writer.FormDataContentType()
}

func TestUploadSizeRetryCollisionAndReuse(t *testing.T) {
	dir := t.TempDir()
	original := fixtureFile(t, dir, "photo.jpg", []byte("old"))
	h := &transfer{host: "phone.test", path: "/link", folder: dir, limit: 6, expires: time.Now().Add(time.Minute), completed: make(chan string, 1)}
	post := func(body []byte, kind, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://phone.test/link", bytes.NewReader(body))
		r.Header.Set("Content-Type", kind)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	oversized, kind := uploadBody(t, "photo.jpg", "1234567")
	if w := post(oversized, kind, ""); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatal(w.Code)
	}
	valid, kind := uploadBody(t, "../photo.jpg", "123456")
	cut := bytes.Index(valid, []byte("123456")) + 2
	if w := post(valid[:cut], kind, ""); w.Code != http.StatusBadRequest {
		t.Fatal(w.Code)
	}
	if w := post(valid, kind, "http://other.test"); w.Code != http.StatusForbidden {
		t.Fatal(w.Code)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("after errors: %v %v", entries, err)
	}
	if w := post(valid, kind, "http://phone.test"); w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), "photo (1).jpg") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if w := post(valid, kind, ""); w.Code != http.StatusGone {
		t.Fatal(w.Code)
	}
	for path, want := range map[string]string{original: "old", filepath.Join(dir, "photo (1).jpg"): "123456"} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("%s: %q, %v", path, got, err)
		}
	}
}

func TestUploadThroughLiveServer(t *testing.T) {
	t.Setenv("TOSS_IP", "127.0.0.1")
	dir := t.TempDir()
	ticket, err := startReceive(context.Background(), dir, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer ticket.stop()
	body, kind := uploadBody(t, "empty.txt", "")
	client := &http.Client{Timeout: 3 * time.Second}
	res, err := client.Post(ticket.url, kind, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	page := readReply(t, res)
	if res.StatusCode != http.StatusCreated || !strings.Contains(page, "File saved.") {
		t.Fatalf("%d %s", res.StatusCode, page)
	}
	result := awaitResult(t, ticket)
	info, err := os.Stat(result.name)
	if result.err != nil || err != nil || info.Size() != 0 {
		t.Fatalf("%+v %v", result, err)
	}
}

func TestLinkExpires(t *testing.T) {
	t.Setenv("TOSS_IP", "127.0.0.1")
	ticket, err := startReceive(context.Background(), t.TempDir(), 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer ticket.stop()
	if result := awaitResult(t, ticket); !errors.Is(result.err, errExpired) {
		t.Fatalf("result: %+v", result)
	}
}

func TestOnlyOneConcurrentSubmission(t *testing.T) {
	h := &transfer{expires: time.Now().Add(time.Minute)}
	var wg sync.WaitGroup
	codes := make(chan int, 12)
	for range cap(codes) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- h.reserve(true)
		}()
	}
	wg.Wait()
	close(codes)
	winners := 0
	for code := range codes {
		switch code {
		case 0:
			winners++
		case http.StatusConflict:
		default:
			t.Fatalf("code %d", code)
		}
	}
	if winners != 1 {
		t.Fatalf("concurrent transfers: %d", winners)
	}
}

func TestRoutingRejectsWrongPathHostAndMethod(t *testing.T) {
	h := &transfer{host: "phone.test", path: "/secret", folder: t.TempDir(), limit: 1 << 10, expires: time.Now().Add(time.Minute), completed: make(chan string, 1)}
	tests := []routeCase{
		{http.MethodGet, "/secret", "phone.test", http.StatusOK, ""},
		{http.MethodGet, "/secret/qr.png", "phone.test", http.StatusOK, ""},
		{http.MethodGet, "/sekre", "phone.test", http.StatusNotFound, ""},
		{http.MethodGet, "/secretx", "phone.test", http.StatusNotFound, ""},
		{http.MethodGet, "/other/qr.png", "phone.test", http.StatusNotFound, ""},
		{http.MethodGet, "/secret/dl/x", "phone.test", http.StatusNotFound, ""},
		{http.MethodGet, "/secret", "attacker.test", http.StatusNotFound, ""},
		{http.MethodPut, "/secret", "phone.test", http.StatusMethodNotAllowed, "GET, HEAD, POST"},
		{http.MethodPost, "/secret/qr.png", "phone.test", http.StatusMethodNotAllowed, "GET, HEAD"},
	}
	checkRoutes(t, h, tests)
}

type routeCase struct {
	method, target, host string
	status               int
	allow                string
}

func checkRoutes(t *testing.T, h *transfer, tests []routeCase) {
	t.Helper()
	for _, tc := range tests {
		r := httptest.NewRequest(tc.method, "http://"+tc.host+tc.target, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status || w.Header().Get("Allow") != tc.allow {
			t.Errorf("%s %s (Host %s): %d, Allow %q", tc.method, tc.target, tc.host, w.Code, w.Header().Get("Allow"))
		}
	}
}

func TestDownloadRoutesUseGetOnly(t *testing.T) {
	file, err := os.Open(fixtureFile(t, t.TempDir(), "plan.txt", []byte("plan")))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	h := &transfer{file: file, name: "plan.txt", size: 4, host: "phone.test", path: "/secret", expires: time.Now().Add(time.Minute), completed: make(chan string, 1)}
	checkRoutes(t, h, []routeCase{
		{http.MethodGet, "/secret", "phone.test", http.StatusOK, ""},
		{http.MethodPost, "/secret", "phone.test", http.StatusMethodNotAllowed, "GET, HEAD"},
		{http.MethodHead, "/secret/dl/plan.txt", "phone.test", http.StatusOK, ""},
		{http.MethodPost, "/secret/dl/plan.txt", "phone.test", http.StatusMethodNotAllowed, "GET, HEAD"},
		{http.MethodGet, "/secret/dl/plan.txt", "phone.test", http.StatusOK, ""},
		// The grace period allows the file to be fetched again.
		{http.MethodGet, "/secret/dl/plan.txt", "phone.test", http.StatusOK, ""},
		{http.MethodGet, "/other/dl/plan.txt", "phone.test", http.StatusNotFound, ""},
	})
}

func TestUploadKeepsSymlinkTargetsIntact(t *testing.T) {
	dir := t.TempDir()
	outside := fixtureFile(t, t.TempDir(), "target.txt", []byte("outside"))
	if err := os.Symlink(outside, filepath.Join(dir, "photo.jpg")); err != nil {
		t.Skip("this system cannot create symlinks:", err)
	}
	h := &transfer{host: "phone.test", path: "/link", folder: dir, limit: 1 << 10, expires: time.Now().Add(time.Minute), completed: make(chan string, 1)}
	body, kind := uploadBody(t, "photo.jpg", "new")
	r := httptest.NewRequest(http.MethodPost, "http://phone.test/link", bytes.NewReader(body))
	r.Header.Set("Content-Type", kind)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "outside" {
		t.Fatalf("file outside the folder changed: %q %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "photo (1).jpg")); err != nil || string(got) != "new" {
		t.Fatalf("saved file: %q %v", got, err)
	}
}

func TestSafeFilename(t *testing.T) {
	reserved := "CON"
	if runtime.GOOS == "windows" {
		reserved = "_CON"
	}
	tests := []struct{ raw, want string }{
		{"photo.jpg", "photo.jpg"},
		{"../photo.jpg", "photo.jpg"},
		{`C:\Users\ann\plan.pdf`, "plan.pdf"},
		{"a\u202egpj.exe", "a_gpj.exe"},
		{"report:v2?.txt", "report_v2_.txt"},
		{"new\nline.txt", "new_line.txt"},
		{".bashrc", "bashrc"},
		{" café.jpg. ", "café.jpg"},
		{"..", ""},
		{"/", ""},
		{"  .  ", ""},
		{"CON", reserved},
	}
	for _, tc := range tests {
		if got := safeFilename(tc.raw); got != tc.want {
			t.Errorf("safeFilename(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestSafeFilenameShortensLongNames(t *testing.T) {
	tests := []struct{ raw, suffix string }{
		{strings.Repeat("a", 300) + ".jpg", "a.jpg"},
		{"x" + strings.Repeat("é", 150) + ".pdf", "é.pdf"},
		// An absurdly long "extension" is shortened like the rest of the name.
		{"a." + strings.Repeat("b", 300), "bbb"},
	}
	for _, tc := range tests {
		got := safeFilename(tc.raw)
		if len(got) > maxNameBytes || !utf8.ValidString(got) || !strings.HasSuffix(got, tc.suffix) {
			t.Errorf("%d bytes, suffix %q: got %d bytes %q", len(tc.raw), tc.suffix, len(got), got)
		}
	}
}

func TestSizeText(t *testing.T) {
	tests := []struct {
		n    int64
		want string
	}{
		{0, "0 B"},
		{1023, "1023 B"},
		{1024, "1 KiB"},
		{1536, "1.5 KiB"},
		{1048524, "1023.9 KiB"},
		{1048575, "1.0 MiB"},
		{5 << 30, "5 GiB"},
		{1 << 40, "1 TiB"},
		{3<<40 + 1<<39, "3.5 TiB"},
	}
	for _, tc := range tests {
		if got := sizeText(tc.n); got != tc.want {
			t.Errorf("sizeText(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}

// formOrigin returns the Origin header a browser sends when a page served with
// the given Referrer-Policy posts a form to its own origin. The Fetch standard
// ("append a request Origin header") replaces the origin with "null" only for
// "no-referrer" in that case.
func formOrigin(policy, origin string) string {
	if policy == "no-referrer" {
		return "null"
	}
	return origin
}

func TestBrowserUploadFormIsAccepted(t *testing.T) {
	t.Setenv("TOSS_IP", "127.0.0.1")
	ticket, err := startReceive(context.Background(), t.TempDir(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer ticket.stop()
	client := &http.Client{Timeout: 3 * time.Second}
	page, err := client.Get(ticket.url)
	if err != nil {
		t.Fatal(err)
	}
	readReply(t, page)
	link, err := url.Parse(ticket.url)
	if err != nil {
		t.Fatal(err)
	}
	body, kind := uploadBody(t, "ticket.pdf", "ticket")
	req, err := http.NewRequest(http.MethodPost, ticket.url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", kind)
	req.Header.Set("Origin", formOrigin(page.Header.Get("Referrer-Policy"), link.Scheme+"://"+link.Host))
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if got := readReply(t, res); res.StatusCode != http.StatusCreated {
		t.Fatalf("the phone's form submission was refused: %d %q", res.StatusCode, got)
	}
}

func TestDebugLogHidesSecret(t *testing.T) {
	t.Setenv("TOSS_IP", "127.0.0.1")
	t.Setenv("TOSS_DEBUG", "1")
	shortGrace(t, 50*time.Millisecond)
	var logs bytes.Buffer
	saved := debugOutput
	debugOutput = &logs
	t.Cleanup(func() { debugOutput = saved })
	file, err := os.Open(fixtureFile(t, t.TempDir(), "plan.txt", []byte("plan")))
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := startSend(context.Background(), file, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer ticket.stop()
	res := downloadFromPage(t, &http.Client{Timeout: 3 * time.Second}, ticket.url)
	if got := readReply(t, res); got != "plan" {
		t.Fatalf("downloaded %q", got)
	}
	awaitResult(t, ticket)
	secret := ticket.url[strings.LastIndex(ticket.url, "/")+1:]
	if text := logs.String(); strings.Contains(text, secret) || !strings.Contains(text, `GET "/<secret>/dl/plan.txt"`) {
		t.Fatalf("log:\n%s", text)
	}
}
