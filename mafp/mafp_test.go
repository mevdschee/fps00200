package mafp

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func init() { pollInterval = 0 }

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The packets in these two tests were recorded from an FPS00200 with --trace.
func TestEncodePacket(t *testing.T) {
	for want, payload := range map[string][]byte{
		"ef01ffffffff010003350039":           {cmdHandshake},
		"ef01ffffffff0100041f000024":         {cmdSlotTable, 0},
		"ef01ffffffff0100040203000a":         {cmdGenFeature, 3},
		"ef01ffffffff0100080401000003e800f9": {cmdSearch, 1, 0, 0, 0x03, 0xe8},
		"ef01ffffffff0100036d0071":           {cmdSlotCount},
		"ef01ffffffff01000566001d0089":       {cmdMatch, 0, 29},
	} {
		if got := hex.EncodeToString(encodePacket(packetCommand, payload)); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestDecodeAnswer(t *testing.T) {
	for in, want := range map[string]struct {
		status Status
		data   string
	}{
		"ef01ffffffff070005004d41009a":     {statusOK, "4d41"},
		"ef01ffffffff07000302000c":         {statusNoFinger, ""},
		"ef01ffffffff07000709000000000017": {statusNotFound, "00000000"},
		"ef01ffffffff07000500001e002a":     {statusOK, "001e"},
		"ef01ffffffff07000301000b":         {0x01, ""}, // match with an empty slot
	} {
		b := unhex(t, in)
		if n, err := packetLen(b); err != nil || n != len(b) {
			t.Errorf("packetLen(%s) = %d, %v", in, n, err)
		}
		status, data, err := decodeAnswer(b)
		if err != nil || status != want.status || hex.EncodeToString(data) != want.data {
			t.Errorf("decodeAnswer(%s) = %v, %x, %v", in, status, data, err)
		}
		b[len(b)-1]++
		if _, _, err := decodeAnswer(b); err == nil {
			t.Errorf("bad checksum accepted in %x", b)
		}
	}
}

// fakeReader simulates the sensor. Fingers are numbers; touches lists what is
// on the sensor for each captured image, with 0 for no finger.
type fakeReader struct {
	prints  map[int]int // slot to finger
	names   map[int]string
	touches []int
	finger  int
	bad     int // how many feature extractions fail
	same    int // how many samples are of the same area
	hung    bool
	fail    map[byte]Status

	out  []byte
	sent []byte // command bytes
}

func newFake() *fakeReader {
	return &fakeReader{prints: map[int]int{}, names: map[int]string{}, fail: map[byte]Status{}}
}

func (f *fakeReader) reset() error { f.hung = false; return nil }
func (f *fakeReader) close() error { return nil }

func (f *fakeReader) bulk(ep byte, buf []byte, _ time.Duration) (int, error) {
	if ep == epIn {
		if len(f.out) == 0 {
			return 0, errTimeout
		}
		// Split long answers to test reassembly.
		n := copy(buf, f.out[:min(len(f.out), 64)])
		f.out = f.out[n:]
		return n, nil
	}
	if !f.hung {
		payload := buf[headerLen : len(buf)-checksumLen]
		f.sent = append(f.sent, payload[0])
		f.out = encodePacket(packetAnswer, f.answer(payload[0], payload[1:]))
	}
	return len(buf), nil
}

func (f *fakeReader) answer(cmd byte, p []byte) []byte {
	if s, ok := f.fail[cmd]; ok {
		return []byte{byte(s)}
	}
	switch cmd {
	case cmdHandshake:
		return []byte("\x00MA")
	case cmdSlotCount:
		return []byte{0, 0, 30}
	case cmdSlotTable:
		out := make([]byte, 33)
		for slot := range f.prints {
			out[1+slot/8] |= 1 << (slot % 8)
		}
		return out
	case cmdGetImage:
		f.finger = 0
		if len(f.touches) > 0 {
			f.finger, f.touches = f.touches[0], f.touches[1:]
		}
		if f.finger == 0 {
			return []byte{byte(statusNoFinger)}
		}
	case cmdGenFeature:
		if f.bad > 0 {
			f.bad--
			return []byte{6}
		}
	case cmdDuplicateArea:
		if f.same > 0 {
			f.same--
			return []byte{1}
		}
	case cmdSearch:
		for slot, finger := range f.prints {
			if finger == f.finger {
				return []byte{0, 0, byte(slot), 0, 99}
			}
		}
		return []byte{byte(statusNotFound), 0, 0, 0, 0}
	case cmdMatch:
		if f.prints[int(p[1])] != f.finger {
			return []byte{byte(statusNoMatch)}
		}
	case cmdStore:
		f.prints[int(p[2])] = f.finger
	case cmdDelete:
		delete(f.prints, int(p[1]))
	case cmdEmpty:
		clear(f.prints)
	case cmdWriteName:
		f.names[int(p[1])] = string(bytes.TrimRight(p[2:], "\x00"))
	case cmdReadName:
		out := make([]byte, 1+nameSize)
		copy(out[1:], f.names[int(p[1])])
		return out
	}
	return []byte{0}
}

func open(t *testing.T, f *fakeReader) *Device {
	t.Helper()
	d := &Device{t: f}
	if err := d.init(); err != nil {
		t.Fatal(err)
	}
	return d
}

func ignore(Event, int) {}

func touches(finger, n int) []int {
	var out []int
	for range n {
		out = append(out, 0, finger, finger, 0)
	}
	return out
}

func TestInitRecovers(t *testing.T) {
	f := newFake()
	f.hung = true
	f.out = []byte("left over")
	open(t, f)
}

func TestEnroll(t *testing.T) {
	f := newFake()
	f.prints[0], f.names[0] = 7, "other"
	f.prints[1] = 8
	f.bad, f.same = 2, 1
	f.touches = touches(5, EnrollSamples+3)
	d := open(t, f)

	seen := map[Event]int{}
	slot, err := d.Enroll(context.Background(), "index", func(ev Event, _ int) { seen[ev]++ })
	if err != nil || slot != 2 {
		t.Fatalf("got slot %d, %v", slot, err)
	}
	if seen[EventSampled] != EnrollSamples || seen[EventBadSample] != 2 || seen[EventSameArea] != 1 {
		t.Errorf("events: %v", seen)
	}
	if slices.Contains(f.sent, cmdEmpty) || f.prints[0] != 7 || f.prints[1] != 8 {
		t.Error("enrolling touched the other prints")
	}
	prints, err := d.Prints()
	want := []Print{{0, "other"}, {1, ""}, {2, "index"}}
	if err != nil || !slices.Equal(prints, want) {
		t.Errorf("got %v, %v", prints, err)
	}
}

func TestEnrollRefused(t *testing.T) {
	f := newFake()
	f.prints[4] = 5
	f.touches = touches(5, 1)
	var dup *DuplicateError
	if _, err := open(t, f).Enroll(context.Background(), "x", ignore); !errors.As(err, &dup) || dup.Slot != 4 {
		t.Errorf("duplicate: got %v", err)
	}

	f = newFake()
	for slot := range 30 {
		f.prints[slot] = 100 + slot
	}
	if _, err := open(t, f).Enroll(context.Background(), "x", ignore); !errors.Is(err, ErrFull) {
		t.Errorf("full: got %v", err)
	}

	f = newFake()
	f.touches = touches(5, EnrollSamples)
	f.fail[cmdStore] = 0x18
	if _, err := open(t, f).Enroll(context.Background(), "x", ignore); !errors.Is(err, Status(0x18)) || f.names[0] != "" {
		t.Errorf("store failure: got %v, name %q", err, f.names[0])
	}
}

func TestEnrollCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := newFake()
	f.touches = touches(5, 3)
	_, err := open(t, f).Enroll(ctx, "x", func(ev Event, samples int) {
		if samples == 2 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || len(f.prints) != 0 || slices.Contains(f.sent, cmdWriteName) {
		t.Errorf("got %v, prints %v", err, f.prints)
	}
}

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		finger, bad, slot int
		ok                bool
	}{{5, 0, 3, true}, {6, 1, 9, true}, {7, 0, 0, false}} {
		f := newFake()
		f.prints = map[int]int{3: 5, 9: 6}
		f.bad = c.bad
		f.touches = touches(c.finger, 2)
		slot, ok, err := open(t, f).Match(context.Background(), []int{3, 9}, ignore)
		if err != nil || slot != c.slot || ok != c.ok {
			t.Errorf("finger %d: got %d, %v, %v", c.finger, slot, ok, err)
		}
	}
}

func TestWaitLift(t *testing.T) {
	f := newFake()
	f.touches = []int{5, 5, 0, 5}
	if err := open(t, f).WaitLift(context.Background()); err != nil || !slices.Equal(f.touches, []int{5}) {
		t.Errorf("got %v, left %v", err, f.touches)
	}
}

func TestFingerTimeout(t *testing.T) {
	d := open(t, newFake())
	d.FingerTimeout = time.Millisecond
	if _, _, err := d.Match(context.Background(), []int{0}, ignore); !errors.Is(err, ErrNoFinger) {
		t.Errorf("got %v", err)
	}
}

func TestDelete(t *testing.T) {
	f := newFake()
	f.prints = map[int]int{3: 5, 9: 6}
	f.names = map[int]string{3: "a", 9: "b"}
	d := open(t, f)
	if err := d.Delete(3); err != nil {
		t.Fatal(err)
	}
	if err := d.SetName(9, strings.Repeat("n", MaxNameLen)); err != nil {
		t.Fatal(err)
	}
	prints, err := d.Prints()
	if err != nil || !slices.Equal(prints, []Print{{9, strings.Repeat("n", MaxNameLen)}}) {
		t.Errorf("got %v, %v", prints, err)
	}
	if err := d.SetName(9, strings.Repeat("n", MaxNameLen+1)); err == nil {
		t.Error("too long name accepted")
	}
}

func TestDiscover(t *testing.T) {
	root := t.TempDir()
	for dir, attrs := range map[string]map[string]string{
		"1-2":     {"idVendor": "3274", "idProduct": "8012", "busnum": "1", "devnum": "12", "serial": "12345678"},
		"1-3":     {"idVendor": "046d", "idProduct": "c08b", "busnum": "1", "devnum": "5"},
		"1-2:1.0": {},
	} {
		os.Mkdir(filepath.Join(root, dir), 0o755)
		for k, v := range attrs {
			os.WriteFile(filepath.Join(root, dir, k), []byte(v+"\n"), 0o644)
		}
	}
	infos, err := discover(root)
	if err != nil || len(infos) != 1 || infos[0].Path != "/dev/bus/usb/001/012" || infos[0].Serial != "12345678" {
		t.Errorf("got %+v, %v", infos, err)
	}
}

func TestNotepadRange(t *testing.T) {
	d := open(t, newFake())
	if _, err := d.ReadNotepad(NotepadPages); err == nil {
		t.Error("page out of range accepted")
	}
	if err := d.WriteNotepad(0, make([]byte, NotepadPageSize+1)); err == nil {
		t.Error("too much data accepted")
	}
}

// A new reader reports all slots as used, with names of only 0xFF.
func TestUninitialized(t *testing.T) {
	f := newFake()
	for slot := range 30 {
		f.prints[slot] = 100 + slot
		f.names[slot] = strings.Repeat("\xff", nameSize)
	}
	d := open(t, f)
	prints, err := d.Prints()
	if err != nil || prints[0].Name != "" || !Uninitialized(prints, 30) {
		t.Errorf("new reader not recognized: %v, %v", prints, err)
	}
	prints[3].Name = "index"
	if Uninitialized(prints, 30) || Uninitialized(nil, 30) || Uninitialized([]Print{{0, ""}}, 30) {
		t.Error("used reader taken for a new one")
	}
}
