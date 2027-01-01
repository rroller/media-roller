package media

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const maxBatchLinks = 20

func parseBatch(form url.Values) ([]downloadRequest, error) {
	for key, values := range form {
		switch key {
		case "urls", "preset", "quality", "start", "duration":
		default:
			return nil, errors.New("unsupported batch option")
		}
		if len(values) != 1 {
			return nil, errors.New("duplicate batch option")
		}
	}
	var requests []downloadRequest
	seen := make(map[string]bool)
	// Validate the entire selection before starting any jobs, so the user
	// can correct a bad line and resubmit without duplicating partial work.
	options := url.Values{}
	for key, values := range form {
		if key != "urls" {
			options[key] = values
		}
	}
	count := 0
	for i, line := range strings.Split(form.Get("urls"), "\n") {
		link := strings.TrimSpace(line)
		if link == "" {
			continue
		}
		count++
		if count > maxBatchLinks {
			return nil, fmt.Errorf("enter up to %d links per batch", maxBatchLinks)
		}
		if len(strings.Fields(link)) != 1 {
			return nil, fmt.Errorf("line %d: enter one URL per line", i+1)
		}
		options.Set("url", link)
		req, err := parseDownloadRequest(options.Encode())
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		if !seen[req.id] {
			seen[req.id] = true
			requests = append(requests, req)
		}
	}
	if len(requests) == 0 {
		return nil, errors.New("enter at least one link")
	}
	return requests, nil
}

func Batch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !isMediaListEnabled() {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid or oversized batch.", http.StatusBadRequest)
		return
	}
	requests, err := parseBatch(r.PostForm)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	for _, req := range requests {
		startDownload(req)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]int{"accepted": len(requests)})
}
