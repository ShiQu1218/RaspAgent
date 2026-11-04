package session

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/acp"
	"github.com/ShiQu1218/RaspAgent/internal/agent/winfiles"
	"github.com/ShiQu1218/RaspAgent/internal/api"
)

func (h *Helper) uploadAttachment(w http.ResponseWriter, r *http.Request) {
	if !ChatWriteDeadline(w, r) {
		return
	}
	s, release, err := h.leaseAgent(r.PathValue("id"))
	if err != nil {
		writeHostError(w, 404, "session_not_found", err)
		return
	}
	defer release()
	h.mu.Lock()
	entry := h.agents[r.PathValue("id")]
	h.mu.Unlock()
	if entry == nil || entry.session != s {
		writeHostError(w, 404, "session_not_found", errors.New("session is closed"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 20<<30)
	name := r.URL.Query().Get("name")
	var attachment api.Attachment
	if h.AttachmentCommand == nil {
		attachment, err = saveAttachment(entry.workingDir, entry.attachmentFolder, name, r.Body)
	} else {
		cmd := h.AttachmentCommand(r.Context(), "upload", entry.workingDir, entry.attachmentFolder, name)
		cmd.Stdin = r.Body
		var data []byte
		data, err = cmd.Output()
		if err == nil {
			var reply attachmentReply
			err = json.Unmarshal(data, &reply)
			attachment = reply.Attachment
			if reply.Error != "" {
				err = errors.New(reply.Error)
			}
			if reply.Exists {
				err = winfiles.ErrExists
			}
		}
	}
	if err != nil {
		status := 400
		if errors.Is(err, winfiles.ErrExists) {
			status = 409
		}
		writeHostError(w, status, "attachment_failed", err)
		return
	}
	h.mu.Lock()
	entry.attachments[attachment.Path] = attachment
	h.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(201)
	_ = json.NewEncoder(w).Encode(attachment)
}

func saveAttachment(workingDir, folder, name string, body io.Reader) (api.Attachment, error) {
	files := winfiles.Workspace(workingDir)
	if err := winfiles.ValidatePath(folder); err != nil {
		return api.Attachment{}, err
	}
	if name == "" || name == "." || strings.ContainsAny(name, "/\\") {
		return api.Attachment{}, winfiles.ErrInvalidName
	}
	if err := winfiles.ValidatePath(name); err != nil {
		return api.Attachment{}, err
	}
	folder = strings.ReplaceAll(folder, `\`, "/")
	parent := ""
	for _, part := range strings.Split(folder, "/") {
		if part == "" || part == "." {
			continue
		}
		parent = filepath.Join(parent, part)
		if _, err := files.CreateFolder(parent); err != nil && !errors.Is(err, winfiles.ErrExists) {
			return api.Attachment{}, err
		}
	}
	path := filepath.Join(parent, name)
	upload, err := files.Create(path, false)
	if err != nil {
		return api.Attachment{}, err
	}
	defer func() {
		if err := upload.Close(); err != nil {
			log.Printf("Close attachment upload: %v", err)
		}
	}()
	if _, err = io.Copy(upload, body); err != nil {
		return api.Attachment{}, err
	}
	if _, err = upload.Commit(); err != nil {
		return api.Attachment{}, err
	}
	file, err := files.Open(path)
	if err != nil {
		return api.Attachment{}, err
	}
	prefix := make([]byte, 512)
	n, readErr := file.Read(prefix)
	closeErr := file.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) || closeErr != nil {
		return api.Attachment{}, errors.Join(readErr, closeErr)
	}
	return api.Attachment{Name: name, Path: filepath.Join(workingDir, path), IsImage: strings.HasPrefix(http.DetectContentType(prefix[:n]), "image/")}, nil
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
			var data []byte
			if h.AttachmentCommand != nil {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				data, err = h.AttachmentCommand(ctx, "image", entry.workingDir, relative).Output()
				cancel()
			} else {
				data, err = readAttachment(entry.workingDir, relative)
			}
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
