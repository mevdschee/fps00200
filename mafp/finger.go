package mafp

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"time"
)

const (
	// EnrollSamples is how many times a finger is sampled for a print. It
	// is what the vendor's own driver uses.
	EnrollSamples = 12

	// The last samples have to show a part of the finger that was not
	// sampled before.
	newAreaSamples = 3

	matchAttempts = 3
)

var pollInterval = 50 * time.Millisecond

// ErrNoFinger is returned when no finger was presented in time.
var ErrNoFinger = errors.New("timed out waiting for a finger")

// ErrFull is returned when all slots are in use.
var ErrFull = errors.New("the reader is full, delete a fingerprint first")

// DuplicateError is returned when an enrolled finger is enrolled again.
type DuplicateError struct {
	Slot int
}

func (e *DuplicateError) Error() string {
	return fmt.Sprintf("this finger is already enrolled in slot %d", e.Slot)
}

// Event tells the user what to do next.
type Event int

const (
	EventTouch     Event = iota // put a finger on the sensor
	EventLift                   // lift the finger
	EventSampled                // a sample was accepted
	EventBadSample              // the image was not usable, try again
	EventSameArea               // move the finger a bit, try again
)

// Progress is called with the number of samples accepted so far.
type Progress func(ev Event, samples int)

// waitImage polls until the sensor captures a finger, or until it sees no
// finger when present is false.
func (d *Device) waitImage(ctx context.Context, present bool) error {
	start := time.Now()
	for {
		status, _, err := d.roundTrip(cmdGetImage)
		if err != nil {
			return err
		}
		if present && status == statusOK || !present && status == statusNoFinger {
			return nil
		}
		if d.FingerTimeout > 0 && time.Since(start) > d.FingerTimeout {
			switch {
			case !present:
				return errors.New("timed out waiting for the finger to be lifted")
			case status != statusNoFinger:
				return fmt.Errorf("%w: %w", ErrNoFinger, status)
			}
			return ErrNoFinger
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

// WaitLift waits until there is no finger on the sensor.
func (d *Device) WaitLift(ctx context.Context) error {
	return d.waitImage(ctx, false)
}

// capture waits for a finger and extracts its features as the given sample.
// It returns false when the image was not usable.
func (d *Device) capture(ctx context.Context, sample int) (bool, error) {
	if err := d.waitImage(ctx, true); err != nil {
		return false, err
	}
	status, _, err := d.roundTrip(cmdGenFeature, byte(sample))
	return status == statusOK, err
}

// Match waits for a finger and compares it with the prints in slots. It
// returns the slot that matches, or false when none does.
func (d *Device) Match(ctx context.Context, slots []int, progress Progress) (int, bool, error) {
	for attempt := 1; ; attempt++ {
		progress(EventTouch, 0)
		ok, err := d.capture(ctx, 1)
		if err != nil {
			return 0, false, err
		}
		if ok {
			break
		}
		if attempt == matchAttempts {
			return 0, false, errors.New("could not get a usable image of the finger")
		}
		progress(EventBadSample, 0)
		if err := d.waitImage(ctx, false); err != nil {
			return 0, false, err
		}
	}
	for _, slot := range slots {
		status, _, err := d.roundTrip(cmdMatch, slotBytes(slot)...)
		if err != nil {
			return 0, false, err
		}
		// The status for a finger that does not match is not documented, so
		// everything but OK counts as no match.
		if status == statusOK {
			return slot, true, nil
		}
	}
	return 0, false, nil
}

// Enroll samples a finger and stores it under name in the first free slot.
// Nothing is stored when it fails or is cancelled.
func (d *Device) Enroll(ctx context.Context, name string, progress Progress) (int, error) {
	if err := CheckName(name); err != nil {
		return 0, err
	}
	slot, err := d.freeSlot()
	if err != nil {
		return 0, err
	}

	for samples := 0; samples < EnrollSamples; {
		progress(EventTouch, samples)
		ok, err := d.capture(ctx, samples+1)
		if err != nil {
			return 0, err
		}
		result := EventBadSample
		if ok {
			result = EventSampled
			if samples >= EnrollSamples-newAreaSamples {
				same, err := d.sameArea()
				if err != nil {
					return 0, err
				}
				if same {
					result = EventSameArea
				}
			}
		}
		if result == EventSampled {
			if err := d.checkDuplicate(); err != nil {
				return 0, err
			}
			samples++
		}
		progress(result, samples)
		if samples < EnrollSamples {
			progress(EventLift, samples)
			if err := d.waitImage(ctx, false); err != nil {
				return 0, err
			}
		}
	}

	if err := d.writeName(slot, name); err != nil {
		return 0, fmt.Errorf("storing the name: %w", err)
	}
	if _, err := d.command(cmdStore, append([]byte{1}, slotBytes(slot)...)...); err != nil {
		d.writeName(slot, "")
		return 0, fmt.Errorf("storing the fingerprint: %w", err)
	}
	return slot, nil
}

func (d *Device) freeSlot() (int, error) {
	count, err := d.SlotCount()
	if err != nil {
		return 0, err
	}
	used, err := d.usedSlots()
	if err != nil {
		return 0, err
	}
	for slot := range count {
		if !slices.Contains(used, slot) {
			return slot, nil
		}
	}
	return 0, ErrFull
}

func (d *Device) sameArea() (bool, error) {
	status, data, err := d.roundTrip(cmdDuplicateArea)
	if err != nil {
		return false, err
	}
	// Some firmware puts the result after the status.
	if len(data) > 0 {
		return data[0] != 0, nil
	}
	return status != statusOK, nil
}

// checkDuplicate searches all stored prints for the finger being enrolled.
func (d *Device) checkDuplicate() error {
	const maxSlots = 1000
	params := append([]byte{1, 0, 0}, slotBytes(maxSlots)...)
	status, data, err := d.roundTrip(cmdSearch, params...)
	if err != nil {
		return err
	}
	if status == statusOK && len(data) >= 2 {
		return &DuplicateError{Slot: int(binary.BigEndian.Uint16(data))}
	}
	return nil
}
