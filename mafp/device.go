// Package mafp talks to the MicroarrayTechnology match-on-chip fingerprint
// sensor (USB 3274:8012) in the Feintech FPS00200 over Linux usbfs.
//
// The sensor does the matching and keeps the fingerprints in its own flash.
// Fingerprint images and templates never leave it.
package mafp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	epOut = 0x03
	epIn  = 0x83

	commandTimeout = 5 * time.Second
	drainTimeout   = 100 * time.Millisecond
)

const (
	cmdGetImage      = 0x01 // capture an image
	cmdGenFeature    = 0x02 // sample number: extract features from the image
	cmdSearch        = 0x04 // buffer, first slot, count: search stored prints
	cmdStore         = 0x06 // buffer, slot: store the enrolled samples
	cmdDelete        = 0x0C // slot, count
	cmdEmpty         = 0x0D // delete all prints
	cmdSlotTable     = 0x1F // page: bitmap of used slots
	cmdSleep         = 0x33 // 0: wait for a finger in low power mode
	cmdHandshake     = 0x35 // answers "MA"
	cmdMatch         = 0x66 // slot: compare the features with one print
	cmdSlotCount     = 0x6D
	cmdDuplicateArea = 0x6F // was the same part of the finger sampled before
	cmdWriteName     = 0x86 // slot, 128 bytes
	cmdReadName      = 0x87 // slot
	cmdInitStatus    = 0x88
)

const nameSize = 128

// MaxNameLen is the longest name in bytes a print can have.
const MaxNameLen = nameSize - 1

// Device is an open reader. It is not safe for concurrent use.
type Device struct {
	Info Info
	// FingerTimeout limits every wait for a finger; 0 waits forever.
	FingerTimeout time.Duration
	// Trace receives a hex dump of all packets when set.
	Trace io.Writer

	t transport
}

// Open opens a reader and checks that it responds. Trace may be nil.
func Open(info Info, trace io.Writer) (*Device, error) {
	t, err := openUSB(info.Path)
	if err != nil {
		return nil, err
	}
	d := &Device{Info: info, Trace: trace, t: t}
	if err := d.init(); err != nil {
		t.close()
		return nil, err
	}
	return d, nil
}

func (d *Device) init() error {
	d.drain()
	if d.handshake() == nil {
		return nil
	}
	// A program that was killed halfway a command leaves the reader
	// confused; a reset fixes that.
	if err := d.t.reset(); err != nil {
		return err
	}
	d.drain()
	return d.handshake()
}

// Close puts the sensor in low power mode and releases it.
func (d *Device) Close() error {
	d.command(cmdSleep, 0)
	return d.t.close()
}

// drain drops answers nobody read.
func (d *Device) drain() {
	buf := make([]byte, maxPacket)
	for range 8 {
		if n, err := d.t.bulk(epIn, buf, drainTimeout); err != nil || n == 0 {
			return
		}
	}
}

func (d *Device) trace(dir string, b []byte) {
	if d.Trace != nil {
		fmt.Fprintf(d.Trace, "%s % x\n", dir, b)
	}
}

// roundTrip sends a command and returns the status and data of the answer.
func (d *Device) roundTrip(cmd byte, params ...byte) (Status, []byte, error) {
	out := encodePacket(packetCommand, append([]byte{cmd}, params...))
	d.trace(">", out)
	n, err := d.t.bulk(epOut, out, commandTimeout)
	if err != nil {
		return 0, nil, fmt.Errorf("sending command 0x%02x: %w", cmd, err)
	}
	if n != len(out) {
		return 0, nil, fmt.Errorf("sending command 0x%02x: short write", cmd)
	}

	var in []byte
	buf := make([]byte, maxPacket)
	for deadline := time.Now().Add(commandTimeout); ; {
		left := time.Until(deadline)
		if left < time.Millisecond {
			return 0, nil, fmt.Errorf("reading the answer to command 0x%02x: %w", cmd, errTimeout)
		}
		n, err := d.t.bulk(epIn, buf, left)
		if err != nil {
			return 0, nil, fmt.Errorf("reading the answer to command 0x%02x: %w", cmd, err)
		}
		in = append(in, buf[:n]...)
		total, err := packetLen(in)
		if err != nil {
			return 0, nil, err
		}
		if total > 0 && len(in) >= total {
			d.trace("<", in)
			return decodeAnswer(in[:total])
		}
	}
}

// command is roundTrip for commands where every status but OK is an error.
func (d *Device) command(cmd byte, params ...byte) ([]byte, error) {
	status, data, err := d.roundTrip(cmd, params...)
	if err != nil {
		return nil, err
	}
	if status != statusOK {
		return nil, fmt.Errorf("command 0x%02x: %w", cmd, status)
	}
	return data, nil
}

func (d *Device) handshake() error {
	data, err := d.command(cmdHandshake)
	if err != nil {
		return fmt.Errorf("the reader does not respond: %w", err)
	}
	if !bytes.HasPrefix(data, []byte("MA")) {
		return fmt.Errorf("unexpected handshake answer % x", data)
	}
	return nil
}

// InitStatus returns the status the sensor reports about its own startup.
// Bit 1 means that it has no calibration data.
func (d *Device) InitStatus() (byte, error) {
	status, _, err := d.roundTrip(cmdInitStatus)
	return byte(status), err
}

// SlotCount returns how many prints the reader can store.
func (d *Device) SlotCount() (int, error) {
	data, err := d.command(cmdSlotCount)
	if err != nil {
		return 0, err
	}
	if len(data) < 2 {
		return 0, errors.New("short answer to the slot count command")
	}
	return int(binary.BigEndian.Uint16(data)), nil
}

func slotBytes(slot int) []byte {
	return binary.BigEndian.AppendUint16(nil, uint16(slot))
}

// usedSlots returns the numbers of the slots that hold a print.
func (d *Device) usedSlots() ([]int, error) {
	data, err := d.command(cmdSlotTable, 0)
	if err != nil {
		return nil, err
	}
	if len(data) < 32 {
		return nil, errors.New("short answer to the slot table command")
	}
	var used []int
	for i, b := range data[:32] {
		for bit := range 8 {
			if b&(1<<bit) != 0 {
				used = append(used, i*8+bit)
			}
		}
	}
	return used, nil
}

// Print is a fingerprint stored in the reader.
type Print struct {
	Slot int
	Name string
}

// Prints lists the stored fingerprints.
func (d *Device) Prints() ([]Print, error) {
	used, err := d.usedSlots()
	if err != nil {
		return nil, err
	}
	prints := make([]Print, 0, len(used))
	for _, slot := range used {
		// A print without a name is still a print.
		status, data, err := d.roundTrip(cmdReadName, slotBytes(slot)...)
		if err != nil {
			return nil, err
		}
		p := Print{Slot: slot}
		if status == statusOK {
			p.Name = decodeName(data)
		}
		prints = append(prints, p)
	}
	return prints, nil
}

// decodeName returns the name in a name record, which is all 0xFF when it
// was never written.
func decodeName(data []byte) string {
	if len(bytes.Trim(data, "\xff")) == 0 {
		return ""
	}
	name, _, _ := bytes.Cut(data, []byte{0})
	return string(name)
}

// Uninitialized reports whether the reader looks like it was never used. A
// new reader says that all its slots are in use, while none has a name.
// Clear makes it usable. Prints enrolled by software that does not write
// names look the same, but only when they fill the reader.
func Uninitialized(prints []Print, slotCount int) bool {
	for _, p := range prints {
		if p.Name != "" {
			return false
		}
	}
	return slotCount > 0 && len(prints) == slotCount
}

// CheckName reports why a name cannot be stored.
func CheckName(name string) error {
	switch {
	case name == "":
		return errors.New("the name is empty")
	case len(name) > MaxNameLen:
		return fmt.Errorf("the name is longer than %d bytes", MaxNameLen)
	case strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r == 0x7F }):
		return errors.New("the name contains control characters")
	}
	return nil
}

// SetName changes the name of the print in a slot.
func (d *Device) SetName(slot int, name string) error {
	if err := CheckName(name); err != nil {
		return err
	}
	return d.writeName(slot, name)
}

func (d *Device) writeName(slot int, name string) error {
	params := make([]byte, 2+nameSize)
	copy(params, slotBytes(slot))
	copy(params[2:], name)
	_, err := d.command(cmdWriteName, params...)
	return err
}

// Delete removes the print in a slot.
func (d *Device) Delete(slot int) error {
	if err := d.writeName(slot, ""); err != nil {
		return err
	}
	_, err := d.command(cmdDelete, append(slotBytes(slot), 0, 1)...)
	return err
}

// Clear removes all prints.
func (d *Device) Clear() error {
	_, err := d.command(cmdEmpty)
	return err
}
