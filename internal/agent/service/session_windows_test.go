package service

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

func TestActiveUserSessionRequiresLoggedOnUser(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state uint32
		user  string
		want  bool
	}{{"login screen", windows.WTSActive, "", false}, {"console user", windows.WTSActive, "test-user", true}, {"disconnected", windows.WTSDisconnected, "test-user", false}} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := activeUserSession([]windows.WTS_SESSION_INFO{{SessionID: 1, State: tc.state}}, func(uint32) (string, error) { return tc.user, nil })
			if err != nil || got != tc.want {
				t.Fatalf("%v %v", got, err)
			}
		})
	}
	if _, err := activeUserSession([]windows.WTS_SESSION_INFO{{State: windows.WTSActive}}, func(uint32) (string, error) { return "", errors.New("query failed") }); err == nil {
		t.Fatal("query error ignored")
	}
}
