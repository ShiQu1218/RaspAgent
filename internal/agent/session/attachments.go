package session

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/ShiQu1218/raspberry-agent/internal/agent/acp"
	"github.com/ShiQu1218/raspberry-agent/internal/agent/winfiles"
	"github.com/ShiQu1218/raspberry-agent/internal/api"
)

func (h *Helper) uploadAttachment(w http.ResponseWriter, r *http.Request) {
	_, release, err := h.leaseAgent(r.PathValue("id"))
	if err != nil {
		writeHostError(w, 404, "session_not_found", err)
		return
	}
	defer release()
	name := r.URL.Query().Get("name")
	if name == "" || name == "." || strings.ContainsAny(name, "/\\") {
		writeHostError(w, 400, "invalid_attachment", winfiles.ErrInvalidName)
		return
	}
	if err = winfiles.ValidatePath(name); err != nil {
		writeHostError(w, 400, "invalid_attachment", err)
		return
	}
	h.mu.Lock()
	entry := h.agents[r.PathValue("id")]
	h.mu.Unlock()
	folder := strings.ReplaceAll(entry.attachmentFolder, `\`, "/")
	parent := ""
	for _, part := range strings.Split(folder, "/") {
		if part == "" || part == "." {
			continue
		}
		parent = filepath.Join(parent, part)
		if _, err = entry.files.CreateFolder(parent); err != nil && !errors.Is(err, winfiles.ErrExists) {
			writeHostError(w, 400, "invalid_attachment_folder", err)
			return
		}
	}
	path := filepath.Join(parent, name)
	upload, err := entry.files.Create(path, false)
	if err != nil {
		status := 400
		if errors.Is(err, winfiles.ErrExists) {
			status = 409
		}
		writeHostError(w, status, "attachment_failed", err)
		return
	}
	defer func() {
		if err := upload.Close(); err != nil {
			log.Printf("Close attachment upload: %v", err)
		}
	}()
	r.Body = http.MaxBytesReader(w, r.Body, 20<<30)
	if _, err = io.Copy(upload, r.Body); err != nil {
		writeHostError(w, 400, "attachment_failed", err)
		return
	}
	if _, err = upload.Commit(); err != nil {
		status := 400
		if errors.Is(err, winfiles.ErrExists) {
			status = 409
		}
		writeHostError(w, status, "attachment_failed", err)
		return
	}
	file, err := entry.files.Open(path)
	if err != nil {
		writeHostError(w, 400, "attachment_failed", err)
		return
	}
	prefix := make([]byte, 512)
	n, readErr := file.Read(prefix)
	closeErr := file.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) || closeErr != nil {
		writeHostError(w, 400, "attachment_failed", errors.Join(readErr, closeErr))
		return
	}
	attachment := api.Attachment{Name: name, Path: filepath.Join(entry.workingDir, path), IsImage: strings.HasPrefix(http.DetectContentType(prefix[:n]), "image/")}
	h.mu.Lock()
	entry.attachments[attachment.Path] = attachment
	h.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(201)
	if err = json.NewEncoder(w).Encode(attachment); err != nil {
		return
	}
}

func (h *Helper) agentPrompt(id string, input api.SessionPrompt, imageSupport bool) (string, []acp.Image, error) {
	h.mu.Lock()
	entry := h.agents[id]
	if entry == nil {
		h.mu.Unlock()
		return "", nil, errors.New("session not found")
	}
	attachments := []api.Attachment{}
	if input.Attachments != nil {
		if len(*input.Attachments) > 128 {
			h.mu.Unlock()
			return "", nil, errors.New("too many attachments")
		}
		for _, a := range *input.Attachments {
			saved, ok := entry.attachments[a.Path]
			if !ok || saved != a {
				h.mu.Unlock()
				return "", nil, errors.New("attachment does not belong to this session")
			}
			attachments = append(attachments, saved)
		}
	}
	h.mu.Unlock()
	text := input.Text
	images := []acp.Image{}
	imageBytes := 0
	for _, a := range attachments {
		if a.IsImage && imageSupport {
			relative, err := filepath.Rel(entry.workingDir, a.Path)
			if err != nil {
				return "", nil, err
			}
			file, err := entry.files.Open(relative)
			if err != nil {
				return "", nil, err
			}
			data, err := io.ReadAll(io.LimitReader(file, 20<<20+1))
			err = errors.Join(err, file.Close())
			if err != nil {
				return "", nil, err
			}
			imageBytes += len(data)
			if len(data) > 20<<20 || imageBytes > 128<<20 {
				return "", nil, errors.New("image attachments exceed size limit")
			}
			mime := http.DetectContentType(data)
			if !strings.HasPrefix(mime, "image/") {
				return "", nil, errors.New("attachment is no longer an image")
			}
			images = append(images, acp.Image{Data: base64.StdEncoding.EncodeToString(data), MimeType: mime})
		} else {
			text += fmt.Sprintf("\nAttachment: %s", a.Path)
		}
	}
	return text, images, nil
}
