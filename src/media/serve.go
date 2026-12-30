package media

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/rs/zerolog/log"
)

/**
This will serve the fetched files to the client
*/

func ServeMedia(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	log.Info().Msgf("Serving file %s", id)
	if id == "" {
		http.Error(w, "Missing file ID", http.StatusBadRequest)
		return
	} else if !isValidId(id) {
		// Try to parse it just to avoid any type of directory traversal attacks
		http.Error(w, "Invalid file ID", http.StatusBadRequest)
		return
	}

	defer holdDownload(id)()
	streamFileToClientById(w, r, id)
}

func streamFileToClientById(w http.ResponseWriter, r *http.Request, id string) {
	files, err := getAllFilesForId(id)
	if err != nil {
		log.Error().Err(err).Msg("Unable to read download")
		http.Error(w, "Unable to read download.", http.StatusInternalServerError)
		return
	}
	if len(files) == 0 {
		http.NotFound(w, r)
		return
	}
	streamFileToClient(w, r, filepath.Join(getMediaDirectory(id), files[0].Name))
}

func streamFileToClient(w http.ResponseWriter, r *http.Request, filename string) {
	// Check if file exists and open
	openfile, err := os.Open(filename)
	if err != nil {
		//File not found, send 404
		log.Error().Msgf("error opening file %s: %v", filename, err)
		http.Error(w, "File not found.", 404)
		return
	}
	defer func() {
		if err := openfile.Close(); err != nil {
			log.Error().Err(err).Msgf("error closing file %s", filename)
		}
	}()

	// Detect the type using only bytes present in the file, including tiny GIFs.
	fileHeader := make([]byte, 512)
	n, err := openfile.Read(fileHeader)
	if err != nil {
		log.Error().Msgf("File not found, couldn't open for reading at %s %v", filename, err)
		http.Error(w, "File not found", 404)
		return
	}

	fileContentType := http.DetectContentType(fileHeader[:n])

	// Keep a quoted filename for iOS Shortcuts, including the actual extension.
	baseName := filepath.Base(filename)
	disposition := "attachment"
	if r.URL.Query().Get("inline") == "1" && imageExtension(filepath.Ext(baseName)) && strings.HasPrefix(fileContentType, "image/") {
		disposition = "inline"
	}
	w.Header().Set("Content-Disposition", disposition+"; filename=\""+baseName+"\"")
	w.Header().Set("Content-Type", fileContentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")

	log.Info().Msgf("Opening file for streaming %s", filename)

	// Send the file
	// We read n bytes from the file already, so we reset the offset back to 0
	if _, err = openfile.Seek(0, 0); err != nil {
		log.Error().Msgf("Error seeking into file %s %v", filename, err)
		http.Error(w, "File not found", 404)
		return
	}
	http.ServeFile(w, r, filename)
}
