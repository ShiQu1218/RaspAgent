package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRunningExecutableCanBeReplaced(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("RASPAGENT_UPDATE_TEST_CHILD") == "1" {
		updater := &Updater{Binary: executable}
		if err := updater.replace([]byte("replacement")); err != nil {
			t.Fatal(err)
		}
		return
	}
	data, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "self-update.exe")
	if err := os.WriteFile(target, data, 0700); err != nil {
		t.Fatal(err)
	}
	child := exec.Command(target, "-test.run=^TestRunningExecutableCanBeReplaced$")
	child.Env = append(os.Environ(), "RASPAGENT_UPDATE_TEST_CHILD=1")
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("self replacement: %v\n%s", err, output)
	}
	contents(t, target, "replacement")
	backup, err := os.Stat(target + ".previous")
	if err != nil || backup.Size() != int64(len(data)) {
		t.Fatalf("previous executable: %v %v", backup, err)
	}
}
