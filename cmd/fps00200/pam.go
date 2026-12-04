package main

import (
	"context"
	"errors"
	"fmt"
	"log/syslog"
	"os"
	"time"

	"github.com/mevdschee/fps00200/internal/pam"
	"github.com/mevdschee/fps00200/mafp"
)

const (
	// The user cannot type a password while PAM waits for a finger.
	pamTimeout  = 10 * time.Second
	pamAttempts = 3
)

// errLogged makes the command fail without printing anything.
var errLogged = errors.New("see the system log")

// runPAM authenticates PAM_USER with a finger. It returns nil only when a
// fingerprint of that user matches.
//
// pam_exec shows all output to the user, so the reason why a finger cannot be
// used goes to the system log.
func runPAM(ctx context.Context, opts options) error {
	err := authenticate(ctx, opts)
	result := "fingerprint accepted"
	if err != nil {
		result = "fingerprint not used: " + err.Error()
	}
	if w, logErr := syslog.New(syslog.LOG_AUTHPRIV|syslog.LOG_INFO, "fps00200"); logErr == nil {
		fmt.Fprintf(w, "%q for user %q: %s", os.Getenv("PAM_SERVICE"), os.Getenv("PAM_USER"), result)
		w.Close()
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, mafp.ErrNoFinger):
		fmt.Println("No finger seen, use your password")
	case errors.Is(err, errNoMatch):
		fmt.Println("No match, use your password")
	case os.Geteuid() != 0:
		return err // started by hand
	}
	return errLogged
}

func authenticate(ctx context.Context, opts options) error {
	req, err := pam.Check()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, pamTimeout)
	defer cancel()
	d, err := open(opts)
	if err != nil {
		return err
	}
	defer d.Close()
	prints, err := d.Prints()
	if err != nil {
		return err
	}
	slots, err := req.Slots(prints)
	if err != nil {
		return err
	}

	fmt.Printf("Touch the fingerprint reader for %s, or wait to type your password\n", req.Service)
	for attempt := 1; ; attempt++ {
		_, ok, err := d.Match(ctx, slots, func(ev mafp.Event, _ int) {
			if ev == mafp.EventBadSample {
				fmt.Println("That was not readable, try again")
			}
		})
		if errors.Is(err, context.DeadlineExceeded) {
			return mafp.ErrNoFinger
		}
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		if attempt == pamAttempts {
			return errNoMatch
		}
		fmt.Println("No match, try again")
		if err := d.WaitLift(ctx); err != nil {
			return err
		}
	}
}
