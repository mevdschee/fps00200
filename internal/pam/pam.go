// Package pam decides whether a fingerprint may be used to authenticate a
// user, for a helper that pam_exec runs as root. Everything in it fails
// closed: on any doubt the user has to type a password.
package pam

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/mevdschee/fps00200/mafp"
)

// UsersFile says which fingerprints belong to which user.
const UsersFile = "/etc/fps00200.users"

// Request is an authentication request that may be answered with a finger.
type Request struct {
	User    string
	Service string
	// Names are the names of the fingerprints of the user.
	Names []string
}

// Check reads the request from the environment set by pam_exec and checks
// that a fingerprint is acceptable for it.
func Check() (*Request, error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("this command is run by pam_exec as root, with the seteuid option")
	}
	// A program that its user can replace must not decide about root access.
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if err := checkRootOwned(exe); err != nil {
		return nil, err
	}
	if t := os.Getenv("PAM_TYPE"); t != "auth" {
		return nil, fmt.Errorf("only PAM type auth is supported, got %q", t)
	}
	r := &Request{User: os.Getenv("PAM_USER"), Service: os.Getenv("PAM_SERVICE")}
	if r.User == "" {
		return nil, errors.New("PAM_USER is not set")
	}

	f, err := os.Open(UsersFile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err := checkRootOwned(UsersFile); err != nil {
		return nil, err
	}
	if r.Names, err = parseUsers(f, r.User); err != nil {
		return nil, err
	}
	if len(r.Names) == 0 {
		return nil, fmt.Errorf("no fingerprints for %s in %s", r.User, UsersFile)
	}

	u, err := user.Lookup(r.User)
	if err != nil {
		return nil, err
	}
	cgroup, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return nil, err
	}
	return r, checkPresent("/run/systemd/sessions", string(cgroup), u.Uid)
}

// checkRootOwned checks that only root can change or replace a file.
func checkRootOwned(path string) error {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	for ; ; path = filepath.Dir(path) {
		fi, err := os.Stat(path)
		if err != nil {
			return err
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != 0 || fi.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("%s can be changed by others than root", path)
		}
		if path == "/" {
			return nil
		}
	}
}

// parseUsers returns the fingerprint names of a user. Lines look like
// "user: fingerprint name"; a user can have several.
func parseUsers(r io.Reader, name string) ([]string, error) {
	var names []string
	s := bufio.NewScanner(r)
	for n := 1; s.Scan(); n++ {
		line := strings.TrimSpace(s.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		u, print, ok := strings.Cut(line, ":")
		u, print = strings.TrimSpace(u), strings.TrimSpace(print)
		if !ok || u == "" || print == "" {
			return nil, fmt.Errorf("%s line %d is not \"user: fingerprint name\"", UsersFile, n)
		}
		if u == name {
			names = append(names, print)
		}
	}
	return names, s.Err()
}

var sessionScope = regexp.MustCompile(`/session-([0-9A-Za-z]+)\.scope`)

// checkPresent checks that the user is logged in at the screen of this
// computer, and that the request does not come from a remote session. Else
// somebody at the desk could approve a request of a remote attacker.
//
// The session of the request is in its cgroup. Programs started by the
// desktop may run outside of any session, then only the first check counts.
func checkPresent(dir, cgroup, uid string) error {
	if m := sessionScope.FindStringSubmatch(cgroup); m != nil {
		s, err := readSession(filepath.Join(dir, m[1]))
		if err != nil {
			return err
		}
		if !s.atScreen() {
			return errors.New("the request does not come from the active local session")
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, f := range files {
		if !f.Type().IsRegular() {
			continue
		}
		if s, err := readSession(filepath.Join(dir, f.Name())); err == nil && s["UID"] == uid && s.atScreen() {
			return nil
		}
	}
	return errors.New("the user has no active local session")
}

// session has the properties systemd-logind keeps of a login session.
type session map[string]string

func (s session) atScreen() bool {
	return s["REMOTE"] == "0" && s["ACTIVE"] == "1" && s["SEAT"] != "" && s["CLASS"] == "user"
}

func readSession(path string) (session, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s := session{}
	for _, line := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			s[k] = v
		}
	}
	return s, nil
}

// Slots returns the slots of the fingerprints of the user. A name that is in
// the reader more than once is refused, since one of them may be an impostor.
func (r *Request) Slots(prints []mafp.Print) ([]int, error) {
	var slots []int
	seen := map[string]bool{}
	for _, p := range prints {
		if !slices.Contains(r.Names, p.Name) {
			continue
		}
		if seen[p.Name] {
			return nil, fmt.Errorf("several fingerprints are named %q", p.Name)
		}
		seen[p.Name] = true
		slots = append(slots, p.Slot)
	}
	if len(slots) == 0 {
		return nil, fmt.Errorf("the reader has no fingerprints of %s", r.User)
	}
	return slots, nil
}
