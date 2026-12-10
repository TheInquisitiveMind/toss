package main

import (
	_ "embed"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
)

//go:embed phone.html
var pageSource string

var phonePage = template.Must(template.New("phone").Parse(pageSource))

type pageData struct {
	Download bool
	FileURL  string
	Name     string
	Size     string
	Expires  string
	Limit    string
	Saved    string
	Error    string
}

func (h *transfer) page(w http.ResponseWriter, status int, saved, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	data := pageData{
		Download: h.file != nil, FileURL: h.fileURL(), Name: h.name, Size: sizeText(h.size),
		Expires: h.expires.Format("15:04:05"), Limit: sizeText(h.limit), Saved: saved, Error: message,
	}
	_ = phonePage.Execute(w, data)
}

var sizeUnits = [...]string{"KiB", "MiB", "GiB", "TiB"}

func sizeText(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	unit, divisor := 0, int64(1024)
	// Choose the unit after rounding, so 1048575 B reads "1.0 MiB", not "1024.0 KiB".
	for unit < len(sizeUnits)-1 && float64(n)/float64(divisor) >= 1023.95 {
		unit++
		divisor <<= 10
	}
	if n%divisor == 0 {
		return fmt.Sprintf("%d %s", n/divisor, sizeUnits[unit])
	}
	return strconv.FormatFloat(float64(n)/float64(divisor), 'f', 1, 64) + " " + sizeUnits[unit]
}
