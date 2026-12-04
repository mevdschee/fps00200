package mafp

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// transport moves raw bytes over the bulk endpoints of the reader.
type transport interface {
	// bulk transfers buf on endpoint ep (bit 7 set means IN). It returns
	// errTimeout when nothing was transferred in time.
	bulk(ep byte, buf []byte, timeout time.Duration) (int, error)
	reset() error
	close() error
}

var errTimeout = errors.New("timeout")

// usbfs talks to a device node in /dev/bus/usb, see
// linux/usbdevice_fs.h.
type usbfs struct {
	f *os.File
}

type bulkTransfer struct {
	ep      uint32
	len     uint32
	timeout uint32 // ms
	data    unsafe.Pointer
}

// ioctl request numbers are direction<<30 | size<<16 | 'U'<<8 | number.
const (
	ioctlBulk             = 3<<30 | unsafe.Sizeof(bulkTransfer{})<<16 | 'U'<<8 | 2
	ioctlClaimInterface   = 2<<30 | 4<<16 | 'U'<<8 | 15
	ioctlReleaseInterface = 2<<30 | 4<<16 | 'U'<<8 | 16
	ioctlReset            = 'U'<<8 | 20
)

const usbInterface = 0

func openUSB(path string) (*usbfs, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	u := &usbfs{f: f}
	if err := u.claim(); err != nil {
		f.Close()
		return nil, err
	}
	return u, nil
}

// ioctl runs with all signals blocked on its thread. usbfs aborts a transfer
// when a signal arrives, and the Go runtime sends itself signals to preempt
// goroutines, which would lose data at random.
func (u *usbfs) ioctl(req uintptr, arg unsafe.Pointer) (int, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var all, old unix.Sigset_t
	for i := range all.Val {
		all.Val[i] = ^all.Val[i]
	}
	if err := unix.PthreadSigmask(unix.SIG_SETMASK, &all, &old); err != nil {
		return 0, err
	}
	defer unix.PthreadSigmask(unix.SIG_SETMASK, &old, nil)
	n, _, errno := unix.Syscall(unix.SYS_IOCTL, u.f.Fd(), req, uintptr(arg))
	if errno != 0 {
		return 0, errno
	}
	return int(n), nil
}

func (u *usbfs) claim() error {
	n := uint32(usbInterface)
	_, err := u.ioctl(ioctlClaimInterface, unsafe.Pointer(&n))
	if errors.Is(err, unix.EBUSY) {
		return errors.New("the reader is in use by another program")
	}
	if err != nil {
		return fmt.Errorf("claiming the USB interface: %w", err)
	}
	return nil
}

func (u *usbfs) release() error {
	n := uint32(usbInterface)
	_, err := u.ioctl(ioctlReleaseInterface, unsafe.Pointer(&n))
	return err
}

func (u *usbfs) bulk(ep byte, buf []byte, timeout time.Duration) (int, error) {
	t := bulkTransfer{
		ep:      uint32(ep),
		len:     uint32(len(buf)),
		timeout: uint32(timeout.Milliseconds()),
		data:    unsafe.Pointer(unsafe.SliceData(buf)),
	}
	n, err := u.ioctl(ioctlBulk, unsafe.Pointer(&t))
	runtime.KeepAlive(buf)
	switch {
	case errors.Is(err, unix.ETIMEDOUT):
		return 0, errTimeout
	case errors.Is(err, unix.ENODEV):
		return 0, errors.New("the reader was disconnected")
	}
	return n, err
}

// reset does a USB port reset. The interface has to be claimed again.
func (u *usbfs) reset() error {
	u.release()
	if _, err := u.ioctl(ioctlReset, nil); err != nil {
		return fmt.Errorf("resetting the reader: %w", err)
	}
	return u.claim()
}

func (u *usbfs) close() error {
	u.release()
	return u.f.Close()
}
