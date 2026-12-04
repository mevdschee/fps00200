package mafp

import (
	"errors"
	"fmt"
)

// These commands are in the command list of the vendor's driver, but that
// driver does not use them. The notepad layout is that of the R30x modules.
const (
	cmdWriteNotepad = 0x18 // page, 32 bytes
	cmdReadNotepad  = 0x19 // page
	cmdCalibrate    = 0x36
	cmdFactoryReset = 0x3B
)

// The notepad is a bit of flash for the user's own data.
const (
	NotepadPages    = 16
	NotepadPageSize = 32
)

// Calibrate calibrates the sensor. There must be no finger on it.
func (d *Device) Calibrate() error {
	_, err := d.command(cmdCalibrate)
	return err
}

// FactoryReset restores the factory settings of the sensor.
func (d *Device) FactoryReset() error {
	_, err := d.command(cmdFactoryReset)
	return err
}

func checkPage(page int) error {
	if page < 0 || page >= NotepadPages {
		return fmt.Errorf("notepad page %d is not in the range 0-%d", page, NotepadPages-1)
	}
	return nil
}

// ReadNotepad returns the contents of a notepad page.
func (d *Device) ReadNotepad(page int) ([]byte, error) {
	if err := checkPage(page); err != nil {
		return nil, err
	}
	data, err := d.command(cmdReadNotepad, byte(page))
	if err != nil {
		return nil, err
	}
	if len(data) < NotepadPageSize {
		return nil, errors.New("short answer to the read notepad command")
	}
	return data[:NotepadPageSize], nil
}

// WriteNotepad replaces a notepad page, padding data with zeros.
func (d *Device) WriteNotepad(page int, data []byte) error {
	if err := checkPage(page); err != nil {
		return err
	}
	if len(data) > NotepadPageSize {
		return fmt.Errorf("a notepad page holds %d bytes, got %d", NotepadPageSize, len(data))
	}
	params := make([]byte, 1+NotepadPageSize)
	params[0] = byte(page)
	copy(params[1:], data)
	_, err := d.command(cmdWriteNotepad, params...)
	return err
}

// Raw sends any command and returns the status and data of the answer.
func (d *Device) Raw(payload []byte) (Status, []byte, error) {
	if len(payload) == 0 || headerLen+len(payload)+checksumLen > maxPacket {
		return 0, nil, errors.New("bad command length")
	}
	return d.roundTrip(payload[0], payload[1:]...)
}
