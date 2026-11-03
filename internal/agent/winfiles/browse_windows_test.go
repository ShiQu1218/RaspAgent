package winfiles

import (
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestBrowseWindowsAttributesAndRoot(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		name       string
		attributes uint32
		visible    bool
	}{
		{"hidden", windows.FILE_ATTRIBUTE_HIDDEN, true},
		{"system", windows.FILE_ATTRIBUTE_SYSTEM, true},
		{"private", windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM, false},
	} {
		path := filepath.Join(root, tc.name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := windows.SetFileAttributes(name, tc.attributes); err != nil {
			t.Fatal(err)
		}
	}
	h := NewHandler(filepath.Join(t.TempDir(), "shares.json"))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/browse?path="+url.QueryEscape(root), nil))
	if w.Code != 200 || strings.Contains(w.Body.String(), "private") || !strings.Contains(w.Body.String(), "hidden") || !strings.Contains(w.Body.String(), "system") {
		t.Fatalf("attributes: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/browse?path="+url.QueryEscape(filepath.VolumeName(root)+`\`), nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"parent":""`) {
		t.Fatalf("root: %d %s", w.Code, w.Body)
	}
}

func TestBrowseWindowsAccessDenied(t *testing.T) {
	root := t.TempDir()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	original, err := windows.GetNamedSecurityInfo(root, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := original.DACL()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:(D;;0x1;;;" + user.User.Sid.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	denied, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(root, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, denied, nil); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := windows.SetNamedSecurityInfo(root, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
			t.Error(err)
		}
	}()
	h := NewHandler(filepath.Join(t.TempDir(), "shares.json"))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/browse?path="+url.QueryEscape(root), nil))
	if w.Code != 403 || !strings.Contains(w.Body.String(), "access_denied") {
		t.Fatalf("unreadable: %d %s", w.Code, w.Body)
	}
}
