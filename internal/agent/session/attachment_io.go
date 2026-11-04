package session

import (
	"encoding/json"
	"errors"
	"io"
	"path/filepath"

	"github.com/ShiQu1218/RaspAgent/internal/agent/winfiles"
	"github.com/ShiQu1218/RaspAgent/internal/api"
)

type attachmentReply struct {
	Attachment api.Attachment `json:"attachment"`
	Error      string         `json:"error,omitempty"`
	Exists     bool           `json:"exists,omitempty"`
}

func readAttachment(root, relative string) ([]byte, error) {
	f, err := winfiles.Workspace(root).Open(relative)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, (20<<20)+1))
	return data, errors.Join(err, f.Close())
}

// AttachmentIO runs file operations as the same account that executes the Pi agent.
func AttachmentIO(args []string, input io.Reader, output io.Writer) error {
	if len(args) < 2 || !filepath.IsAbs(args[1]) {
		return errors.New("an absolute attachment workspace is required")
	}
	switch {
	case args[0] == "upload" && len(args) == 4:
		a, err := saveAttachment(args[1], args[2], args[3], input)
		reply := attachmentReply{Attachment: a, Exists: errors.Is(err, winfiles.ErrExists)}
		if err != nil {
			reply.Error = err.Error()
		}
		return json.NewEncoder(output).Encode(reply)
	case args[0] == "image" && len(args) == 3:
		data, err := readAttachment(args[1], args[2])
		if err != nil {
			return err
		}
		_, err = output.Write(data)
		return err
	default:
		return errors.New("invalid attachment operation")
	}
}
