package pam

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mevdschee/fps00200/mafp"
)

func TestParseUsers(t *testing.T) {
	const file = "# comment\n\nalice: right index\nbob:thumb\n alice : left-index \n"
	for user, want := range map[string][]string{"alice": {"right index", "left-index"}, "bob": {"thumb"}, "ali": nil, "root": nil} {
		if got, err := parseUsers(strings.NewReader(file), user); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: got %q, %v", user, got, err)
		}
	}
	for _, bad := range []string{"alice", "alice:", ": thumb"} {
		if _, err := parseUsers(strings.NewReader(bad), "alice"); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestCheckPresent(t *testing.T) {
	const (
		local    = "UID=1000\nACTIVE=1\nREMOTE=0\nSEAT=seat0\nCLASS=user\n"
		switched = "UID=1000\nACTIVE=0\nREMOTE=0\nSEAT=seat0\nCLASS=user\n"
		ssh      = "UID=1000\nACTIVE=1\nREMOTE=1\nCLASS=user\n"
		greeter  = "UID=1000\nACTIVE=1\nREMOTE=0\nSEAT=seat0\nCLASS=greeter\n"
		other    = "UID=1001\nACTIVE=1\nREMOTE=0\nSEAT=seat0\nCLASS=user\n"
	)
	const desktop = "0::/user.slice/user-1000.slice/user@1000.service/app.slice/terminal.scope\n"
	const inC2 = "0::/user.slice/user-1000.slice/session-c2.scope\n"
	const in5 = "0::/user.slice/user-1000.slice/session-5.scope\n"
	for _, c := range []struct {
		name     string
		sessions map[string]string
		cgroup   string
		ok       bool
	}{
		{"terminal in the session", map[string]string{"c2": local}, inC2, true},
		{"terminal started by systemd", map[string]string{"c2": local}, desktop, true},
		{"ssh only", map[string]string{"5": ssh}, in5, false},
		{"ssh while logged in locally", map[string]string{"c2": local, "5": ssh}, in5, false},
		{"switched to another user", map[string]string{"c2": switched, "c3": other}, inC2, false},
		{"other user at the screen", map[string]string{"c3": other}, desktop, false},
		{"login screen", map[string]string{"c1": greeter}, desktop, false},
		{"unknown session", map[string]string{"c2": local}, in5, false},
		{"no sessions", nil, desktop, false},
	} {
		dir := t.TempDir()
		for id, s := range c.sessions {
			os.WriteFile(filepath.Join(dir, id), []byte(s), 0o644)
		}
		if err := checkPresent(dir, c.cgroup, "1000"); (err == nil) != c.ok {
			t.Errorf("%s: got %v", c.name, err)
		}
	}
}

func TestSlots(t *testing.T) {
	r := &Request{User: "alice", Names: []string{"index", "thumb"}}
	prints := []mafp.Print{{Slot: 0, Name: "index"}, {Slot: 1, Name: "bob"}, {Slot: 2}, {Slot: 4, Name: "thumb"}}
	if got, err := r.Slots(prints); err != nil || !slices.Equal(got, []int{0, 4}) {
		t.Errorf("got %v, %v", got, err)
	}
	if _, err := r.Slots(append(prints, mafp.Print{Slot: 5, Name: "index"})); err == nil {
		t.Error("duplicate name accepted")
	}
	if _, err := r.Slots(prints[1:3]); err == nil {
		t.Error("no prints accepted")
	}
}

func TestCheckRootOwned(t *testing.T) {
	if err := checkRootOwned("/etc/passwd"); err != nil {
		t.Error(err)
	}
	// The directory is writable by others, also when the tests run as root.
	dir := t.TempDir()
	os.Chmod(dir, 0o777)
	file := filepath.Join(dir, "f")
	os.WriteFile(file, nil, 0o644)
	if checkRootOwned(file) == nil {
		t.Error("file in a writable directory accepted")
	}
}
