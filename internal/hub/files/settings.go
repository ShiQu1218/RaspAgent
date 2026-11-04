package files

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
)

func uploadSettings(w http.ResponseWriter, r *http.Request, db *sql.DB, runner *ops.Runner, id int64) {
	if r.Method != "GET" && r.Method != "PUT" {
		w.WriteHeader(405)
		return
	}
	var settings api.UploadSettings
	if r.Method == "PUT" {
		r.Body = http.MaxBytesReader(w, r.Body, 65536)
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		var input *api.UploadSettings
		if err := d.Decode(&input); err != nil || input == nil {
			identity.Error(w, 400, "invalid_upload_settings", "Invalid upload settings")
			return
		}
		settings = *input
		if err := d.Decode(new(any)); err != io.EOF {
			identity.Error(w, 400, "invalid_upload_settings", "Expected one settings object")
			return
		}
	}
	login, ok := identity.HumanFrom(r.Context())
	if !ok {
		identity.Error(w, 401, "human_required", "Human identity is required")
		return
	}
	class, op := ops.Read, "upload_settings_read"
	if r.Method == "PUT" {
		class, op = ops.PermissionAdmin, "upload_settings_write"
	}
	invalid := false
	_, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: op, Class: class, Target: "hub"}, func(ctx context.Context) (any, error) {
		if db == nil {
			return nil, errSettings
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		var shareData string
		err = tx.QueryRowContext(ctx, "SELECT settings FROM file_shares WHERE id=?", id).Scan(&shareData)
		if errors.Is(err, sql.ErrNoRows) {
			shareData = "[]"
		} else if err != nil {
			return nil, err
		}
		var shares []api.Share
		if err = json.Unmarshal([]byte(shareData), &shares); err != nil {
			return nil, err
		}
		if r.Method == "GET" {
			var data string
			err = tx.QueryRowContext(ctx, "SELECT settings FROM upload_settings WHERE id=?", id).Scan(&data)
			if err == nil {
				if err = json.Unmarshal([]byte(data), &settings); err != nil {
					return nil, err
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
		for _, location := range []*api.FileLocation{settings.DefaultLocation, settings.CameraLocation} {
			if location == nil {
				continue
			}
			exists := false
			for _, share := range shares {
				if share.Name == location.Share {
					exists = true
					break
				}
			}
			folder := strings.ReplaceAll(location.Folder, `\`, "/")
			valid := utf8.ValidString(folder) && !strings.HasPrefix(folder, "/") && !strings.ContainsAny(folder, ":\x00")
			for _, part := range strings.Split(folder, "/") {
				if part == ".." {
					valid = false
				}
			}
			if r.Method == "PUT" && (!exists || !valid) {
				invalid = true
				return nil, errors.New("upload location must be inside a current share")
			}
			bad := !exists || !valid
			location.Invalid = &bad
		}
		if r.Method == "PUT" {
			data, err := json.Marshal(settings)
			if err != nil {
				return nil, err
			}
			if _, err = tx.ExecContext(ctx, "INSERT INTO upload_settings(id,settings) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET settings=excluded.settings", id, string(data)); err != nil {
				return nil, err
			}
		}
		return nil, tx.Commit()
	})
	if err != nil {
		if invalid {
			identity.Error(w, 400, "invalid_upload_location", "Upload location must be inside a current share")
		} else {
			identity.Error(w, 503, "upload_settings_unavailable", "Upload settings are unavailable")
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(settings); err != nil {
		return
	}
}
