// Command fps00200 manages the Feintech FPS00200 USB fingerprint reader on
// Linux.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mevdschee/fps00200/internal/udev"
	"github.com/mevdschee/fps00200/mafp"
)

const usage = `fps00200 - manage the Feintech FPS00200 fingerprint reader

Usage:
  fps00200 info                    show the reader and how full it is
  fps00200 list                    list the stored fingerprints
  fps00200 enroll <name>           store a finger
  fps00200 verify <print>          check a finger against one fingerprint
  fps00200 identify                find out which fingerprint a finger matches
  fps00200 rename <print> <name>   change the name of a fingerprint
  fps00200 delete <print>          delete a fingerprint *
  fps00200 clear                   delete all fingerprints *
  fps00200 notepad                 show the reader's 16 pages of 32 bytes of user memory
  fps00200 write-notepad <page> <text>
                                   replace a page of the user memory *
  fps00200 calibrate               calibrate the sensor *
  fps00200 factory-reset           restore the factory settings of the sensor *
  fps00200 raw <hex>               send any command, such as "1f 00" *
  fps00200 udev-rule               print the udev rule granting device access

  fps00200 pam                     authenticate a user for sudo, run by pam_exec (see README)

Commands marked * ask you to type YES first, unless you pass --yes.

A <print> is a slot number or a name, as shown by list.

Flags:
  -d <reader>       path or serial number, when several readers are connected
  --timeout <time>  how long to wait for a finger (default 30s, 0 is forever)
  --yes             do not ask for confirmation
  --trace           show the USB packets on stderr

Exit status: 0 on success or a match, 1 when the finger does not match,
2 on errors.
`

const (
	exitNoMatch = 1
	exitError   = 2
)

var errNotConfirmed = errors.New("not confirmed")

const uninitialized = `all slots are in use but none has a name: this looks like a new reader that
was never initialized, run "fps00200 clear" once to make it usable`

// errNoMatch makes the command exit with exitNoMatch.
var errNoMatch = errors.New("no match")

type options struct {
	device  string
	timeout time.Duration
	trace   bool
	yes     bool
}

type command struct {
	args int
	run  func(ctx context.Context, d *mafp.Device, opts options, args []string) error
}

var commands = map[string]command{
	"info":     {0, cmdInfo},
	"list":     {0, cmdList},
	"ls":       {0, cmdList},
	"enroll":   {1, cmdEnroll},
	"verify":   {1, cmdVerify},
	"identify": {0, cmdIdentify},
	"rename":   {2, cmdRename},
	"delete":   {1, cmdDelete},
	"rm":       {1, cmdDelete},
	"clear":    {0, cmdClear},

	"notepad":       {0, cmdNotepad},
	"write-notepad": {2, cmdWriteNotepad},
	"calibrate":     {0, cmdCalibrate},
	"factory-reset": {0, cmdFactoryReset},
	"raw":           {1, cmdRaw},
}

func main() {
	err := run(os.Args[1:])
	switch {
	case err == nil:
	case errors.Is(err, errLogged):
		os.Exit(exitError)
	case errors.Is(err, errNoMatch):
		fmt.Fprintln(os.Stderr, err)
		os.Exit(exitNoMatch)
	case errors.Is(err, context.Canceled), errors.Is(err, errNotConfirmed):
		fmt.Fprintln(os.Stderr, "cancelled, nothing was changed")
		os.Exit(exitError)
	default:
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(exitError)
	}
}

func run(args []string) error {
	var opts options
	flags := flag.NewFlagSet("fps00200", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&opts.device, "d", "", "")
	flags.DurationVar(&opts.timeout, "timeout", 30*time.Second, "")
	flags.BoolVar(&opts.trace, "trace", false, "")
	flags.BoolVar(&opts.yes, "yes", false, "")
	pos, err := parseArgs(flags, args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Print(usage)
		return nil
	}
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(exitError)
	}

	name, pos := pos[0], pos[1:]
	switch name {
	case "help":
		fmt.Print(usage)
		return nil
	case "udev-rule":
		fmt.Print(udev.Rule)
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if name == "pam" && len(pos) == 0 {
		return runPAM(ctx, opts)
	}
	cmd, ok := commands[name]
	if !ok {
		return fmt.Errorf("unknown command %q, see fps00200 help", name)
	}
	if len(pos) != cmd.args {
		return fmt.Errorf("%s takes %d argument(s), got %d, see fps00200 help", name, cmd.args, len(pos))
	}

	d, err := open(opts)
	if err != nil {
		return err
	}
	defer d.Close()
	return cmd.run(ctx, d, opts, pos)
}

// parseArgs allows flags before, between and after the arguments. Everything
// after -- is an argument.
func parseArgs(flags *flag.FlagSet, args []string) ([]string, error) {
	var rest []string
	for i, a := range args {
		if a == "--" {
			args, rest = args[:i], args[i+1:]
			break
		}
	}
	var pos []string
	for {
		if err := flags.Parse(args); err != nil {
			return nil, err
		}
		if flags.NArg() == 0 {
			return append(pos, rest...), nil
		}
		pos = append(pos, flags.Arg(0))
		args = flags.Args()[1:]
	}
}

func open(opts options) (*mafp.Device, error) {
	infos, err := mafp.Discover()
	if err != nil {
		return nil, err
	}
	info, err := selectReader(infos, opts.device)
	if err != nil {
		return nil, err
	}
	var trace io.Writer
	if opts.trace {
		trace = os.Stderr
	}
	d, err := mafp.Open(info, trace)
	if errors.Is(err, fs.ErrPermission) {
		return nil, errors.New(permissionHelp(info))
	}
	if err != nil {
		return nil, err
	}
	d.FingerTimeout = opts.timeout
	return d, nil
}

func selectReader(infos []mafp.Info, want string) (mafp.Info, error) {
	if len(infos) == 0 {
		return mafp.Info{}, fmt.Errorf("no reader found (USB %04x:%04x)", mafp.VendorID, mafp.ProductID)
	}
	if want == "" {
		if len(infos) == 1 {
			return infos[0], nil
		}
		var b strings.Builder
		b.WriteString("several readers found, choose one with -d:")
		for _, i := range infos {
			fmt.Fprintf(&b, "\n  %s  serial %s", i.Path, i.Serial)
		}
		return mafp.Info{}, errors.New(b.String())
	}
	for _, i := range infos {
		if i.Path == want || i.Serial == want {
			return i, nil
		}
	}
	return mafp.Info{}, fmt.Errorf("no reader with path or serial number %q", want)
}

func permissionHelp(info mafp.Info) string {
	self := "fps00200"
	if exe, err := os.Executable(); err == nil && !strings.HasPrefix(exe, os.TempDir()) {
		self = exe
	}
	return fmt.Sprintf(`no read/write access to %s

Install the udev rule to give the logged-in user access:
  %s udev-rule | sudo tee /etc/udev/rules.d/%s >/dev/null
  sudo udevadm control --reload-rules && sudo udevadm trigger --subsystem-match=usb --attr-match=idVendor=%04x --action=add`,
		info.Path, self, udev.RuleName, mafp.VendorID)
}

// findPrint looks a print up by slot number or name.
func findPrint(prints []mafp.Print, s string) (mafp.Print, error) {
	if slot, err := strconv.Atoi(s); err == nil {
		for _, p := range prints {
			if p.Slot == slot {
				return p, nil
			}
		}
		return mafp.Print{}, fmt.Errorf("slot %d is empty", slot)
	}
	var found []mafp.Print
	for _, p := range prints {
		if p.Name == s {
			found = append(found, p)
		}
	}
	switch len(found) {
	case 0:
		return mafp.Print{}, fmt.Errorf("no fingerprint named %q", s)
	case 1:
		return found[0], nil
	}
	return mafp.Print{}, fmt.Errorf("several fingerprints are named %q, use the slot number", s)
}

// checkNewName refuses names that findPrint could not find back.
func checkNewName(prints []mafp.Print, name string) error {
	if err := mafp.CheckName(name); err != nil {
		return err
	}
	if _, err := strconv.Atoi(name); err == nil {
		return errors.New("a name cannot be a number, that would look like a slot")
	}
	for _, p := range prints {
		if p.Name == name {
			return fmt.Errorf("slot %d is already named %q", p.Slot, name)
		}
	}
	return nil
}

func describe(p mafp.Print) string {
	name := p.Name
	switch {
	case name == "":
		name = "(no name)"
	case mafp.CheckName(name) != nil:
		name = strconv.Quote(name)
	}
	return fmt.Sprintf("%d\t%s", p.Slot, name)
}

// showProgress prints instructions on stderr, so stdout only has results.
func showProgress(total int) mafp.Progress {
	return func(ev mafp.Event, samples int) {
		switch ev {
		case mafp.EventTouch:
			if total == 0 || samples == 0 {
				fmt.Fprintln(os.Stderr, "Touch the sensor")
			} else {
				fmt.Fprintln(os.Stderr, "Touch the sensor again, with a slightly different part of the finger")
			}
		case mafp.EventLift:
			fmt.Fprintln(os.Stderr, "Lift your finger")
		case mafp.EventSampled:
			fmt.Fprintf(os.Stderr, "[%d/%d] ", samples, total)
			if samples == total {
				fmt.Fprintln(os.Stderr, "Done")
			}
		case mafp.EventBadSample:
			fmt.Fprintln(os.Stderr, "That was not readable, try again")
		case mafp.EventSameArea:
			fmt.Fprintln(os.Stderr, "That part was already sampled, move your finger a bit")
		}
	}
}

func cmdInfo(_ context.Context, d *mafp.Device, _ options, _ []string) error {
	status, err := d.InitStatus()
	if err != nil {
		return err
	}
	count, err := d.SlotCount()
	if err != nil {
		return err
	}
	prints, err := d.Prints()
	if err != nil {
		return err
	}
	fmt.Printf("reader:       %s %s\n", d.Info.Manufacturer, d.Info.Product)
	fmt.Printf("path:         %s\n", d.Info.Path)
	fmt.Printf("serial:       %s\n", d.Info.Serial)
	fmt.Printf("init status:  0x%02x\n", status)
	fmt.Printf("fingerprints: %d of %d\n", len(prints), count)
	if mafp.Uninitialized(prints, count) {
		fmt.Fprintln(os.Stderr, uninitialized)
	}
	return nil
}

func cmdList(_ context.Context, d *mafp.Device, _ options, _ []string) error {
	prints, err := d.Prints()
	if err != nil {
		return err
	}
	count, err := d.SlotCount()
	if err != nil {
		return err
	}
	if mafp.Uninitialized(prints, count) {
		fmt.Fprintln(os.Stderr, uninitialized)
	}
	if len(prints) == 0 {
		fmt.Fprintln(os.Stderr, "no fingerprints stored")
	}
	for _, p := range prints {
		fmt.Println(describe(p))
	}
	return nil
}

func cmdEnroll(ctx context.Context, d *mafp.Device, _ options, args []string) error {
	prints, err := d.Prints()
	if err != nil {
		return err
	}
	if err := checkNewName(prints, args[0]); err != nil {
		return err
	}
	slot, err := d.Enroll(ctx, args[0], showProgress(mafp.EnrollSamples))
	if errors.Is(err, mafp.ErrFull) && mafp.Uninitialized(prints, len(prints)) {
		return errors.New(uninitialized)
	}
	if err != nil {
		return err
	}
	fmt.Println(describe(mafp.Print{Slot: slot, Name: args[0]}))
	return nil
}

func match(ctx context.Context, d *mafp.Device, prints []mafp.Print) error {
	slots := make([]int, len(prints))
	for i, p := range prints {
		slots[i] = p.Slot
	}
	slot, ok, err := d.Match(ctx, slots, showProgress(0))
	if err != nil {
		return err
	}
	if !ok {
		return errNoMatch
	}
	for _, p := range prints {
		if p.Slot == slot {
			fmt.Println(describe(p))
		}
	}
	return nil
}

func cmdVerify(ctx context.Context, d *mafp.Device, _ options, args []string) error {
	prints, err := d.Prints()
	if err != nil {
		return err
	}
	p, err := findPrint(prints, args[0])
	if err != nil {
		return err
	}
	return match(ctx, d, []mafp.Print{p})
}

func cmdIdentify(ctx context.Context, d *mafp.Device, _ options, _ []string) error {
	prints, err := d.Prints()
	if err != nil {
		return err
	}
	if len(prints) == 0 {
		return errors.New("no fingerprints stored, add one with fps00200 enroll")
	}
	return match(ctx, d, prints)
}

func cmdRename(_ context.Context, d *mafp.Device, _ options, args []string) error {
	prints, err := d.Prints()
	if err != nil {
		return err
	}
	p, err := findPrint(prints, args[0])
	if err != nil {
		return err
	}
	if err := checkNewName(prints, args[1]); err != nil {
		return err
	}
	return d.SetName(p.Slot, args[1])
}

func cmdDelete(ctx context.Context, d *mafp.Device, opts options, args []string) error {
	prints, err := d.Prints()
	if err != nil {
		return err
	}
	p, err := findPrint(prints, args[0])
	if err != nil {
		return err
	}
	if err := confirm(ctx, opts, os.Stdin, fmt.Sprintf("This deletes fingerprint %q in slot %d.", p.Name, p.Slot)); err != nil {
		return err
	}
	return d.Delete(p.Slot)
}

func cmdClear(ctx context.Context, d *mafp.Device, opts options, _ []string) error {
	prints, err := d.Prints()
	if err != nil {
		return err
	}
	if err := confirm(ctx, opts, os.Stdin, fmt.Sprintf("This deletes all fingerprints (%d stored).", len(prints))); err != nil {
		return err
	}
	return d.Clear()
}

// confirm asks the user to type YES, unless --yes was given. It reads in the background, so that
// ctrl+c works while it waits.
func confirm(ctx context.Context, opts options, in io.Reader, warning string) error {
	if opts.yes {
		return nil
	}
	fmt.Fprintf(os.Stderr, "%s\nType YES to continue: ", warning)
	answer := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(in).ReadString('\n')
		answer <- strings.TrimSpace(line)
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case a := <-answer:
		if a != "YES" {
			return errNotConfirmed
		}
		return nil
	}
}

func cmdNotepad(_ context.Context, d *mafp.Device, _ options, _ []string) error {
	for page := range mafp.NotepadPages {
		data, err := d.ReadNotepad(page)
		if err != nil {
			return fmt.Errorf("page %d: %w", page, err)
		}
		fmt.Printf("%d\t% x\t%q\n", page, data, bytes.TrimRight(data, "\x00\xff"))
	}
	return nil
}

func cmdWriteNotepad(ctx context.Context, d *mafp.Device, opts options, args []string) error {
	page, err := strconv.Atoi(args[0])
	if err != nil {
		return fmt.Errorf("bad page number %q", args[0])
	}
	if err := confirm(ctx, opts, os.Stdin, fmt.Sprintf("This overwrites page %d of the user memory.", page)); err != nil {
		return err
	}
	return d.WriteNotepad(page, []byte(args[1]))
}

func cmdCalibrate(ctx context.Context, d *mafp.Device, opts options, _ []string) error {
	if err := confirm(ctx, opts, os.Stdin, "This replaces the calibration of the sensor. Keep your finger off it."); err != nil {
		return err
	}
	return d.Calibrate()
}

func cmdFactoryReset(ctx context.Context, d *mafp.Device, opts options, _ []string) error {
	if err := confirm(ctx, opts, os.Stdin, "This restores the factory settings and may delete all fingerprints and the calibration."); err != nil {
		return err
	}
	return d.FactoryReset()
}

func cmdRaw(ctx context.Context, d *mafp.Device, opts options, args []string) error {
	payload, err := hex.DecodeString(strings.Join(strings.Fields(args[0]), ""))
	if err != nil {
		return err
	}
	if err := confirm(ctx, opts, os.Stdin, fmt.Sprintf("This sends command % x, which can change or break the reader.", payload)); err != nil {
		return err
	}
	status, data, err := d.Raw(payload)
	if err != nil {
		return err
	}
	fmt.Printf("status 0x%02x, data % x\n", byte(status), data)
	return nil
}
