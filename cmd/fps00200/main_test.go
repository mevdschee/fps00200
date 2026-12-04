package main

import (
	"context"
	"flag"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/mevdschee/fps00200/mafp"
)

func TestParseArgs(t *testing.T) {
	flags := flag.NewFlagSet("", flag.ContinueOnError)
	trace := flags.Bool("trace", false, "")
	pos, err := parseArgs(flags, []string{"rename", "--trace", "1", "--", "--trace", "-x"})
	if err != nil || !*trace || !slices.Equal(pos, []string{"rename", "1", "--trace", "-x"}) {
		t.Errorf("got %q, trace %v, %v", pos, *trace, err)
	}
}

func TestFindPrint(t *testing.T) {
	prints := []mafp.Print{{Slot: 0, Name: "thumb"}, {Slot: 3, Name: "index"}, {Slot: 4, Name: "index"}}
	for arg, want := range map[string]int{"0": 0, "thumb": 0, "3": 3, "1": -1, "index": -1, "pinky": -1} {
		p, err := findPrint(prints, arg)
		if (err != nil) != (want < 0) || err == nil && p.Slot != want {
			t.Errorf("findPrint(%q) = %v, %v", arg, p, err)
		}
	}
}

func TestCheckNewName(t *testing.T) {
	prints := []mafp.Print{{Slot: 0, Name: "thumb"}}
	for name, ok := range map[string]bool{"index": true, "left index": true, "thumb": false, "12": false, "": false, "a\nb": false} {
		if err := checkNewName(prints, name); (err == nil) != ok {
			t.Errorf("checkNewName(%q) = %v", name, err)
		}
	}
}

func TestConfirm(t *testing.T) {
	for in, ok := range map[string]bool{"YES\n": true, "YES": true, "yes\n": false, "y\n": false, "\n": false, "": false} {
		if err := confirm(context.Background(), options{}, strings.NewReader(in), ""); (err == nil) != ok {
			t.Errorf("confirm with %q = %v", in, err)
		}
	}
	if err := confirm(context.Background(), options{yes: true}, strings.NewReader(""), ""); err != nil {
		t.Errorf("confirm with --yes = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, w := io.Pipe()
	defer w.Close()
	if err := confirm(ctx, options{}, r, ""); err == nil {
		t.Error("confirmed after ctrl+c")
	}
}
