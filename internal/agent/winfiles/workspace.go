package winfiles

import "path/filepath"

// Workspace applies share path rules without cleaning another session's active uploads.
func Workspace(root string) *FS {
	canonical, err := canonicalPath(root)
	if err == nil {
		canonical, err = filepath.Abs(canonical)
	}
	return &FS{roots: []string{canonical}, err: err}
}

func ValidatePath(name string) error { _, err := validPath(name); return err }
