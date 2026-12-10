package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// maxNameBytes leaves room for " (n)" within the common 255-byte name limit.
	maxNameBytes = 220
	// maxExtBytes is the longest extension kept when a long name is shortened.
	maxExtBytes = 16
	// maxCopies bounds the search for a free "name (n).ext".
	maxCopies = 9999
)

const tooLargeMessage = "The file is larger than the size limit."

type uploadError struct {
	status  int
	message string
}

func inputError(err error) *uploadError {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return &uploadError{http.StatusRequestEntityTooLarge, tooLargeMessage}
	}
	return &uploadError{http.StatusBadRequest, "Could not read the whole file. Please choose it again."}
}

func (h *transfer) receive(w http.ResponseWriter, r *http.Request) (string, *uploadError) {
	r.Body = http.MaxBytesReader(w, r.Body, h.limit+(1<<20))
	reader, err := r.MultipartReader()
	if err != nil {
		return "", inputError(err)
	}
	part, err := reader.NextPart()
	if err != nil {
		return "", inputError(err)
	}
	name := safeFilename(part.FileName())
	if part.FormName() != "file" || name == "" {
		return "", &uploadError{http.StatusBadRequest, "Choose one file to send."}
	}
	writeError := &uploadError{http.StatusInternalServerError, "Saving on the laptop failed. Check the free disk space and the folder permissions."}
	// Every file operation stays inside the chosen folder, even if it contains symlinks.
	root, err := os.OpenRoot(h.folder)
	if err != nil {
		return "", writeError
	}
	defer root.Close()
	staged := ".toss-" + rand.Text() + ".part"
	tmp, err := root.OpenFile(staged, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", writeError
	}
	defer func() { _ = root.Remove(staged) }()
	n, copyErr := io.Copy(tmp, io.LimitReader(part, h.limit+1))
	closeErr := tmp.Close()
	if n > h.limit {
		return "", &uploadError{http.StatusRequestEntityTooLarge, tooLargeMessage}
	}
	if copyErr != nil {
		var diskError *os.PathError
		if errors.As(copyErr, &diskError) {
			return "", writeError
		}
		return "", inputError(copyErr)
	}
	if closeErr != nil {
		return "", writeError
	}
	// Verify the closing multipart boundary before publishing any file.
	if _, err := reader.NextPart(); err != io.EOF {
		return "", inputError(err)
	}
	if err := r.Context().Err(); err != nil {
		return "", inputError(err)
	}
	final, err := publish(root, staged, name)
	if err != nil {
		return "", writeError
	}
	return filepath.Join(h.folder, final), nil
}

func safeFilename(raw string) string {
	name := path.Base(strings.ReplaceAll(raw, `\`, "/"))
	if name == "/" {
		return ""
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	if len(name) > maxNameBytes {
		// Shorten the stem and keep a sensible extension, so the file still opens.
		ext := filepath.Ext(name)
		if len(ext) > maxExtBytes {
			ext = ""
		}
		stem := truncateUTF8(strings.TrimSuffix(name, ext), maxNameBytes-len(ext))
		name = strings.TrimRight(stem, " .") + ext
	}
	if name == "" {
		return ""
	}
	if !filepath.IsLocal(name) {
		name = "_" + name
	}
	return name
}

// truncateUTF8 cuts s to at most limit bytes without splitting a character.
func truncateUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// publish gives the staged upload its final name without replacing any file.
// When name is taken it tries "name (1).ext", "name (2).ext" and so on.
func publish(root *os.Root, staged, name string) (string, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for number := 0; number <= maxCopies; number++ {
		candidate := name
		if number > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", stem, number, ext)
		}
		// Reserve the name exclusively, then replace our empty file with the upload.
		// This also works on USB volumes without support for hard links.
		reservation, err := root.OpenFile(candidate, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := reservation.Close(); err != nil {
			_ = root.Remove(candidate)
			return "", err
		}
		if err := root.Rename(staged, candidate); err != nil {
			_ = root.Remove(candidate)
			return "", err
		}
		return candidate, nil
	}
	return "", fmt.Errorf("too many files named %s", name)
}
